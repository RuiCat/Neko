#!/usr/bin/env python3
"""审计 Set* 方法：列出「定义了但非测试代码里没有调用点」的那些。

为什么需要它：WS 端点曾经完全没有鉴权，根因是 `Pusher.SetKeys` 定义了却
从没被调用——两个校验分支都不成立，任何请求都能连上。这类「装配置的方法
没人调」的洞不会自己暴露：服务正常、日志正常、功能正常。

**它只报「可疑」，不报「错误」。** 常见的误报来源：
  · 构造时传参（NewHub(provider, …) 之后不需要 SetProvider）
  · 内部赋值（SetRoots 里顺手设了 workspaces）
  · 给嵌入方/tests 的 API（Store.SetFileSystem）
  · 可选钩子，没装就是不启用（Bus.SetObserver、Driver.SetErrorHandler）

每次都得逐条看「字段有没有消费端」：只有「字段只写不读」才是真死代码，
「字段有读、只是没人装」多半是可选钩子或设计如此。

用法：
    python3 tools/setAudit.py            # 扫当前仓库
    python3 tools/setAudit.py --root ..  # 指定根目录
"""
import argparse, collections, os, re, sys

SKIP_DIRS = {'.local', '.git', 'node_modules', 'vendor'}

DEF_PATTERN = re.compile(r'^func \([^)]*?\*?(\w+)\) (Set[A-Z]\w*)\(')
CALL_PATTERN = re.compile(r'\.(Set[A-Z]\w*)\(')


def scan(root):
    defs = {}
    calls = collections.Counter()
    for dirpath, dirnames, filenames in os.walk(root):
        dirnames[:] = [d for d in dirnames if d not in SKIP_DIRS]
        for name in filenames:
            if not name.endswith('.go') or name.endswith('_test.go'):
                continue
            path = os.path.join(dirpath, name)
            try:
                text = open(path, encoding='utf-8').read()
            except OSError:
                continue
            for line in text.split('\n'):
                m = DEF_PATTERN.match(line)
                if m:
                    defs[(m.group(1), m.group(2))] = path
            for m in CALL_PATTERN.finditer(text):
                calls[m.group(1)] += 1
    return defs, calls


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--root', default='.', help='仓库根目录')
    args = ap.parse_args()

    defs, calls = scan(args.root)
    never = [(t, m, p) for (t, m), p in sorted(defs.items()) if calls[m] == 0]

    print('定义 %d 个 Set* 方法' % len(defs))
    print('非测试代码里没有调用点的：%d 个' % len(never))
    print()
    for typ, method, path in never:
        rel = os.path.relpath(path, args.root)
        print('  (%s) %-28s %s' % (typ, method, rel))
    if never:
        print()
        print('以上都是「可疑」不是「错误」——逐条确认字段有没有消费端：')
        print('  字段只写不读   → 死代码，删')
        print('  字段有读没人装 → 多半是可选钩子/构造传参/给嵌入方的 API')
    return 0


if __name__ == '__main__':
    sys.exit(main())
