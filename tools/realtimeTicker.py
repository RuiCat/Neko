#!/usr/bin/env python3
"""长时间真实时钟压测：按真实时间推进世界时间，同时记录资源曲线。

前八种压测都是「一次性推进世界时间」，机器实际只跑了几十秒。
这个脚本反过来：外挂一个 ticker，每 N 秒真实时间推进 M 分钟世界时间，
跑几十轮，每分钟记录 RSS / 数据目录 / 诊断数。

它抓到过的问题：
  · 角色连醒 19.5 小时不睡（睡眠阈值抄错了对象，见 docs/autonomy.md）
  · 交互日志只写不删（见 docs/stress-testing.md 第九节）

用法：
    export NEKO_BASE=http://127.0.0.1:9233/mcp
    export NEKO_KEY=<管理凭据>
    python3 tools/realtimeTicker.py --rounds 60 --step 30 --interval 30

注意：会推进世界时间，别对着正在给人用的环境跑。
"""
import argparse, json, os, subprocess, sys, time, urllib.request

def call(base, key, sid, payload):
    headers = {"Content-Type": "application/json",
               "Accept": "application/json, text/event-stream",
               "Authorization": "Bearer " + key}
    if sid:
        headers["Mcp-Session-Id"] = sid
    req = urllib.request.Request(base, data=json.dumps(payload).encode(), headers=headers)
    resp = urllib.request.urlopen(req, timeout=120)
    new_sid = resp.headers.get("Mcp-Session-Id") or sid
    body = resp.read().decode()
    for line in body.split("\n"):
        if line.startswith("data: "):
            return json.loads(line[6:]), new_sid
    return None, new_sid

def tool(base, key, sid, name, args=None):
    d, sid = call(base, key, sid, {"jsonrpc": "2.0", "id": 9, "method": "tools/call",
                                   "params": {"name": name, "arguments": args or {}}})
    r = (d or {}).get("result", {})
    text = r.get("content", [{}])[0].get("text", "")
    try:
        return json.loads(text), sid
    except Exception:
        return {"_text": text}, sid

def rss_mb():
    pid = subprocess.run(["pgrep", "-x", "neko-mcp"], capture_output=True, text=True).stdout.split()
    if not pid:
        return -1.0
    out = subprocess.run(["ps", "-o", "rss=", "-p", pid[0]], capture_output=True, text=True).stdout.strip()
    return int(out) / 1024 if out else -1.0

def dir_mb(path):
    total = 0
    for root, _, files in os.walk(path):
        for f in files:
            try:
                total += os.path.getsize(os.path.join(root, f))
            except OSError:
                pass
    return total / 1048576

def dig(obj, *keys):
    cur = obj
    for k in keys:
        if not isinstance(cur, dict) or k not in cur:
            return None
        cur = cur[k]
    return cur

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--rounds", type=int, default=60)
    ap.add_argument("--step", type=int, default=30, help="每轮推进多少世界分钟")
    ap.add_argument("--interval", type=int, default=30, help="每轮之间等多少真实秒")
    ap.add_argument("--entity", default="角色:猫猫")
    ap.add_argument("--data-dir", default="",
                    help="数据目录；留空则不统计（宿主机和容器里的路径不一样，猜错会显示 0MB）")
    ap.add_argument("--log", default="/tmp/realtime.log")
    args = ap.parse_args()

    base = os.environ.get("NEKO_BASE", "http://127.0.0.1:9233/mcp")
    key = os.environ.get("NEKO_KEY", "")
    if not key:
        sys.exit("请设置 NEKO_KEY（管理凭据）")

    _, sid = call(base, key, None, {"jsonrpc": "2.0", "id": 1, "method": "initialize",
                                    "params": {"protocolVersion": "2025-06-18", "capabilities": {},
                                               "clientInfo": {"name": "ticker", "version": "1"}}})
    call(base, key, sid, {"jsonrpc": "2.0", "method": "notifications/initialized"})

    out = open(args.log, "w", buffering=1)
    out.write("轮  世界时间             饱食/水/疲/力  状态        RSS     数据   诊断\n")
    started = time.time()
    failures = 0
    for i in range(args.rounds):
        t0 = time.time()
        try:
            _, sid = tool(base, key, sid, "state_machine_tick", {"advance_minutes": args.step})
        except Exception as e:
            failures += 1
            out.write("%3d TICK 失败: %s\n" % (i + 1, str(e)[:70]))
            time.sleep(5)
            continue
        try:
            clock, sid = tool(base, key, sid, "world_clock", {})
            state, sid = tool(base, key, sid, "entity_state_get",
                              {"entity": args.entity, "path": "", "diagnostics": "none"})
            data = state.get("数据") or state.get("data") or {}
            b = dig(data, "身体", "饱食"); w = dig(data, "身体", "水分")
            f = dig(data, "睡眠", "疲劳"); s = dig(data, "身体", "体力")
            st = dig(data, "状态", "身体")
            diag, sid = tool(base, key, sid, "diagnostics_query", {"limit": 1})
            total = diag.get("summary", {}).get("total", "?")
            size = ("%4.0fMB" % dir_mb(args.data_dir)) if args.data_dir else "  n/a "
            out.write("%3d %s  %s/%s/%s/%s  %-10s %5.1fMB %s  %s\n" % (
                i + 1, str(clock.get("worldTime", "?"))[:19], b, w, f, s, st,
                rss_mb(), size, total))
        except Exception as e:
            out.write("%3d 读取失败: %s\n" % (i + 1, str(e)[:70]))
        time.sleep(max(0, args.interval - (time.time() - t0)))

    out.write("\n完成：%d 轮，tick 失败 %d 次，用时 %.0f 分钟\n"
              % (args.rounds, failures, (time.time() - started) / 60))
    out.close()

if __name__ == "__main__":
    main()
