# 示例内容层

一组可以直接 `neko-data apply` 导入的最小数据集：一个世界、一栋房子（四间房）、
一只猫娘。用来在没有私有角色数据时把系统跑起来。

```bash
# 建库并导入
./bin/neko-data --store=sqlite --data-dir /tmp/neko-data --scripts-dir scripts \
  apply --content examples/content

# 校验（不写盘）
./bin/neko-data --store=sqlite --data-dir /tmp/neko-data --scripts-dir scripts \
  apply --content examples/content --dry-run
```

## 为什么示例不进 `scripts/`

`scripts/` 是**内核层**：只有模板（`@定义`/`@实体`）与规则。内容是数据，
由 `apply` 物化。分开的好处是同一个内核可以服务多套内容（不同角色、不同世界），
而内核不需要知道任何具体角色的名字。

## 内容层的三条约定

1. **不写派生字段。** 体力、疲劳、饥饿这些由脚本在 tick 里算，手写会和结算打架。
   内容层只写「这个角色是谁、在哪、日程是什么」。
2. **场景引用写实体 ID。** `位置.场景 = "客厅"` 指的是 id 为 `客厅` 的场景实体。
3. **角色的组合链决定它能跑哪些规则。** `[角色基础, 角色定义:猫娘]` 意味着它
   拥有全部内核 + 猫娘种族修饰。

## 私有内容放 `private/`

`private/` 被 `.gitignore` 排除，用来放真实角色数据（不合进仓库）。
`apply` 默认就读它，也可以用 `--content` 指定别处。
