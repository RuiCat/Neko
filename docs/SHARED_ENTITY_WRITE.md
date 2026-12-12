# 共享实体对普通凭据只读

## 怎么发现的

给梦梦的凭据加 `世界` 到 `entities` 之后（目的是让她的客户端能显示世界状态栏），我说了句「加了世界她能读但**不能写**，写要显式指定」。实测发现这句话是错的：

```
$ 梦梦的 key → entity_state_set {entity: "世界", values: {"状态.阶段": "又被改了"}}
{"entity":"世界","ok":true,"paths":["状态.阶段"]}

$ 猫猫的 key → entity_state_get {entity: "世界", paths: ["状态.阶段"]}
{"值":"又被改了"}          ← 猫猫立刻读到了
```

**世界是所有人的共享实体，被一个角色改了所有角色都能看见。**

## 两个原因叠在一起

### 1. `checkEntityAccess` 判的是「看不看得见」

```go
case owner == "world":
    // 全局库里的东西（场景/世界/物品）对所有连接可见。
    return nil
```

全局库对所有连接可见——所以这道检查放行了。它从来没打算区分读和写。

### 2. `checkEntityWrite` 里 `Binds` 判断放得太前

第一版修法加了 `checkEntityWrite`，但写成：

```go
if entityID == "" || principal.Binds(entityID) {
    return nil          // ← 绑定了就当自己的
}
if owner == "world" {
    return ErrSharedEntityReadOnly
}
```

为了能读而绑定的 `世界`，`Binds()` 返回 true，于是提前 return nil。

**「绑定了它」和「它是私有的」是两件事。** 前者只说明这条连接看得见它，后者才决定能不能独占着改。

## 修法

```go
// 共享实体的判断必须在 Binds 之前。
if s.router != nil {
    if owner, _ := s.router.Resolve(principal.Entity, entityID); owner == "world" {
        return ErrSharedEntityReadOnly
    }
}
if isSharedEntityName(entityID) {
    return ErrSharedEntityReadOnly
}
```

两点：

- **顺序**：共享实体判断在 `Binds` 之前。
- **两道判据**：`router` 判 `owner=="world"`（权威，能覆盖任意新增场景）；没 router 的装配（测试、单库模式）按名字兜底 `世界/房子/卧室/客厅/厨房/浴室`。

`checkEntityAccess` **不动**——它也被读路径（`batchQuery` / `observation`）调用，在里面拦等于连读都不许了。

## 错误信息要能区分两件事

用独立错误值而不是拼字符串：

```
❌ 共享实体（世界/场景）对普通凭据只读；要改它请用管理凭据，或走 world_clock 这类专门工具
```

「没权限看」和「能看不能写」的处置方式完全不同，调用方要能分辨。

## 实测

| 操作 | 梦梦 key | 猫猫 key |
|---|---|---|
| 读 世界 | ✅ | ✅ |
| 写 世界 | ❌ 只读 | ❌ 只读 |
| 批写「梦梦 + 世界」 | ❌ 整批拒绝 | ❌ |
| 写自己的实体 | ✅ | ✅ |

## 顺带修的一次事故

实测时把 `世界.状态.阶段` 写成了「测试」「又被改了」。`world_clock` 只报 `phase` 不改它，得推一次 tick 让 `wPhase`（规则 600）从 `环境.当前时间` 重新派生：

```
$ state_machine_tick {scope: "世界", advance_minutes: 1}
wPhase: 状态.阶段 又被改了 → 清晨
```

这类派生字段被写坏后能自愈，是因为有规则在盯着它。**没有规则盯着的字段写坏了就是坏的**——这也是为什么共享实体应该只读。

## 一次假警报

重启后日志出现 `replayed=114 skipped=0 failed=27`，看着像 27 个脚本挂了。

真因是**同时起了两个进程**：`podman exec -d` 里那份启动命令执行了，随后我的脚本又起了一份，两个抢 sqlite 写锁。杀掉全部后重新起一次就回到 `replayed=141 failed=0`。

判断依据：`failed=27` 而 `skipped=0` —— 真失败通常会伴随 skipped 或直接报错退出，纯 failed 且数量不等于总数，八成是竞争。
