#!/usr/bin/env python3
"""WebSocket 多客户端同步回归测试。

守的四件事：

  1. 同一分区多个连接 → 收到完全一致的帧（广播，不是抢）
  2. delta 按分区正确路由 → A 的变更不进 B 的分区
  3. 慢客户端不拖累快客户端 → 一个连接不 recv，另一个照常收全
  4. 跨凭据越权被拒 → 梦梦的 key 订不了猫猫的分区

为什么需要它：ws 的「多客户端」很容易看起来对——连上了、有帧、不断线。
真正的性质在细节里：帧数是否**一致**、变更是否**进对分区**、慢客户端是否
**阻塞了别人**。这三件都没法用肉眼从日志看出来。

前置：只依赖标准库（手写 WebSocket 客户端），因为服务端推的帧不带 mask，
解析比实现一个完整客户端简单得多。

用法：
    export NEKO_URL=http://127.0.0.1:9233
    export NEKO_KEY=<admin 凭据>
    python3 tools/wsMultiClient.py

    # 想同时测跨凭据隔离，再给一把非管理凭据：
    export NEKO_KEY_OTHER=<另一把> NEKO_ENTITY_OTHER=角色:梦梦
"""
import base64
import json
import os
import socket
import struct
import sys
import threading
import time
import urllib.parse
import urllib.request

# ── 传输层：手写 WebSocket 客户端 ────────────────────────────────


class WSClient:
    """最小 WebSocket 客户端：握手 + 读帧。

    不实现写帧（服务端的 ping/pong 由它自己发，我们只读），因为被测的是
    推送方向。需要发 subscribe 的场景另说——这里不需要。
    """

    def __init__(self, base, token, partition, label, subprotocol_prefix="neko.token."):
        self.label = label
        self.buf = b""
        self.frames = 0
        self.by_type = {}
        self.by_entity = {}
        parsed = urllib.parse.urlparse(base)
        host, port = parsed.hostname, parsed.port or 80
        path = "/ws"
        if partition:
            path += "?partition=" + urllib.parse.quote(partition, safe=":,*")
        key = base64.b64encode(os.urandom(16)).decode()
        request = (
            f"GET {path} HTTP/1.1\r\nHost: {host}:{port}\r\n"
            "Upgrade: websocket\r\nConnection: Upgrade\r\n"
            f"Sec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\n"
            f"Sec-WebSocket-Protocol: {subprotocol_prefix}{token}\r\n\r\n"
        )
        self.sock = socket.create_connection((host, port), timeout=20)
        self.sock.sendall(request.encode())
        while b"\r\n\r\n" not in self.buf:
            chunk = self.sock.recv(4096)
            if not chunk:
                raise RuntimeError("握手期间连接被关闭")
            self.buf += chunk
        head, self.buf = self.buf.split(b"\r\n\r\n", 1)
        status = head.decode(errors="replace").split("\r\n")[0]
        if " 101 " not in status:
            self.sock.close()
            raise RuntimeError(status)

    def _exact(self, n):
        while len(self.buf) < n:
            chunk = self.sock.recv(65536)
            if not chunk:
                raise RuntimeError("连接已关闭")
            self.buf += chunk
        out, self.buf = self.buf[:n], self.buf[n:]
        return out

    def read_frame(self):
        """返回 (opcode, payload)。服务端帧不带 mask。"""
        first, second = self._exact(2)
        opcode = first & 0x0F
        length = second & 0x7F
        if length == 126:
            length = struct.unpack(">H", self._exact(2))[0]
        elif length == 127:
            length = struct.unpack(">Q", self._exact(8))[0]
        mask = self._exact(4) if second & 0x80 else None
        payload = self._exact(length)
        if mask:
            payload = bytes(c ^ mask[i % 4] for i, c in enumerate(payload))
        return opcode, payload

    def loop(self, stop):
        self.sock.settimeout(1.0)
        while not stop.is_set():
            try:
                opcode, payload = self.read_frame()
            except (socket.timeout, TimeoutError):
                continue
            except Exception:
                return
            if opcode not in (1, 2):
                continue
            self.frames += 1
            try:
                frame = json.loads(payload)
            except Exception:
                continue
            kind = frame.get("type", "?")
            self.by_type[kind] = self.by_type.get(kind, 0) + 1
            if kind == "delta":
                entity = frame.get("entity", "?")
                self.by_entity[entity] = self.by_entity.get(entity, 0) + 1

    def reset(self):
        self.frames = 0
        self.by_type = {}
        self.by_entity = {}

    def close(self):
        try:
            self.sock.close()
        except Exception:
            pass


# ── MCP 调用（用来制造变更） ──────────────────────────────────


def mcp_call(base, token, name, args):
    payload = {"jsonrpc": "2.0", "id": 1, "method": "tools/call",
               "params": {"name": name, "arguments": args}}
    request = urllib.request.Request(
        base + "/mcp", data=json.dumps(payload).encode(),
        headers={"Content-Type": "application/json",
                 "Accept": "application/json, text/event-stream",
                 "Authorization": "Bearer " + token})
    return urllib.request.urlopen(request, timeout=90).read()


# ── 测试 ────────────────────────────────────────────────────


def check(name, ok, detail=""):
    print(("  ✅ " if ok else "  ❌ ") + name + ((" — " + detail) if detail and not ok else ""))
    return ok


def test_broadcast(base, token, partition):
    """同一分区 3 个连接必须收到一致的帧。"""
    print("\n[1] 同一分区多连接：帧是否一致")
    clients = []
    try:
        for i in range(3):
            clients.append(WSClient(base, token, partition, f"#{i + 1}"))
    except Exception as exc:
        check("建立 3 个连接", False, str(exc))
        return False

    stop = threading.Event()
    for client in clients:
        threading.Thread(target=client.loop, args=(stop,), daemon=True).start()
    time.sleep(1.5)
    for client in clients:
        client.reset()

    # 用 tick 制造一次广播（心跳型，所有连接都应该收到，不依赖实体是否变化）
    mcp_call(base, token, "state_machine_tick", {"advance_minutes": 30})
    time.sleep(2.5)

    counts = [c.by_type.get("tick", 0) for c in clients]
    ok = all(n >= 1 for n in counts) and len(set(counts)) == 1
    check("三个连接都收到 tick 且数量一致", ok, f"各连接 tick 帧数 = {counts}")

    stop.set()
    time.sleep(0.8)
    for client in clients:
        client.close()
    return ok


def test_partition_routing(base, token, entity_a):
    """改 A 的字段，A 自己的分区和聚合分区都应该收到。

    第二个连接用**聚合分区**（`*`）而不是另一个实体分区——因为凭据绑定
    决定了能订哪个分区：绑猫猫的 key 订不了梦梦的分区（那是正确行为，
    见 [4]）。想用两个实体分区对照，得给两把不同的凭据。

    聚合分区在这里的作用是「对照组」：它收全部变更，如果它收到了而
    A 的分区没收到，才是真的路由问题。
    """
    print(f"\n[2] delta 分区路由：改 {entity_a}，它的分区与聚合分区都该收到")
    own = WSClient(base, token, entity_a, f"订阅 {entity_a}")
    agg = None
    try:
        agg = WSClient(base, token, "*", "订阅聚合")
    except RuntimeError as exc:
        # 非管理凭据订不了聚合分区。那就只验「自己的分区收到了」。
        print(f"  （跳过聚合对照：{exc}）")
    try:
        stop = threading.Event()
        threading.Thread(target=own.loop, args=(stop,), daemon=True).start()
        if agg is not None:
            threading.Thread(target=agg.loop, args=(stop,), daemon=True).start()
        time.sleep(1.5)
        own.reset()
        if agg is not None:
            agg.reset()

        mcp_call(base, token, "entity_state_set",
                 {"entity": entity_a, "path": "生活.无聊", "value": "37"})
        time.sleep(2.0)

        got_own = own.by_entity.get(entity_a, 0)
        ok = check(f"{entity_a} 分区收到自己的 delta", got_own >= 1, f"收到 {got_own} 条")
        if agg is not None:
            got_agg = agg.by_entity.get(entity_a, 0)
            ok &= check("聚合分区也收到同一条", got_agg >= 1, f"收到 {got_agg} 条")
        return ok
    finally:
        stop.set()
        time.sleep(0.5)
        own.close()
        if agg is not None:
            agg.close()


def test_slow_client_isolation(base, token):
    """一个连接不读，不能拖累另一个。"""
    print("\n[3] 慢客户端隔离：一个不 recv，另一个照常收全")

    # 慢客户端：连上就放着，永不读
    try:
        slow = WSClient(base, token, "*", "慢客户端(不读)")
    except Exception as exc:
        check("建立慢连接", False, str(exc))
        return False

    fast = WSClient(base, token, "*", "快客户端")
    stop = threading.Event()
    threading.Thread(target=fast.loop, args=(stop,), daemon=True).start()
    time.sleep(1.0)
    fast.reset()

    writes = 40
    started = time.time()
    for i in range(writes):
        mcp_call(base, token, "entity_state_set",
                 {"entity": "角色:猫猫", "path": "生活.无聊", "value": str(i % 100)})
    elapsed = time.time() - started
    time.sleep(3.0)

    deltas = fast.by_type.get("delta", 0)
    ok = check(f"{writes} 次写入耗时 {elapsed:.1f}s（未被慢客户端阻塞）", elapsed < writes * 0.5)
    ok &= check(f"快客户端收到全部 {writes} 条 delta", deltas >= writes, f"收到 {deltas} 条")

    stop.set()
    time.sleep(0.5)
    fast.close()
    slow.close()
    return ok


def test_cross_credential(base, admin, other, other_entity):
    """非管理凭据订别人分区必须被拒。"""
    print(f"\n[4] 跨凭据越权：{other_entity} 的凭据订 {other_entity} 以外的分区")
    try:
        WSClient(base, other, other_entity, "自己的分区")
        check(f"{other_entity} 的凭据能订自己的分区", True)
    except Exception as exc:
        check(f"{other_entity} 的凭据能订自己的分区", False, str(exc))
        return False

    try:
        client = WSClient(base, other, "角色:猫猫", "越权")
        client.close()
        check("越权订阅被拒绝", False, "居然握手成功了")
        return False
    except RuntimeError as exc:
        return check("越权订阅被拒绝", "401" in str(exc), str(exc))


def main():
    base = os.environ.get("NEKO_URL", "http://127.0.0.1:9233").rstrip("/")
    token = os.environ.get("NEKO_KEY", "")
    if not token:
        sys.exit("请设置 NEKO_KEY（管理凭据）")

    print("=== WebSocket 多客户端同步回归 ===")
    print(f"服务：{base}")

    results = []
    results.append(test_broadcast(base, token, "角色:猫猫"))
    results.append(test_partition_routing(base, token, "角色:猫猫"))
    results.append(test_slow_client_isolation(base, token))

    other = os.environ.get("NEKO_KEY_OTHER", "")
    if other:
        results.append(test_cross_credential(
            base, token, other, os.environ.get("NEKO_ENTITY_OTHER", "角色:梦梦")))
    else:
        print("\n[4] 跨凭据越权：跳过（未设 NEKO_KEY_OTHER）")

    passed = sum(1 for r in results if r)
    print(f"\n=== {passed}/{len(results)} 项通过 ===")
    return 0 if passed == len(results) else 1


if __name__ == "__main__":
    sys.exit(main())
