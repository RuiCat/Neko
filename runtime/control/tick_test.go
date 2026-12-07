package control

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/RuiCat/Neko/neko/engine"
)

// addTransitionRule installs a rule that always writes one state path so a tick
// produces a transition and therefore attempts a store save.
func (env *testEnv) addTransitionRule(t *testing.T) {
	t.Helper()
	env.runtime.Machine.AddRule(engine.Rule{
		ID: "r_control_test", Match: "角色基础[*]", Priority: 1, Enabled: true,
		Branches: []engine.Branch{{Then: []engine.Op{{
			Op: "set", Path: "{e}.状态.控制测试", Value: "已触发",
		}}}},
	})
}

// TestTickSuccess checks the 200 payload shape of /tick.
func TestTickSuccess(t *testing.T) {
	env := newTestEnv(t, Options{})
	recorder := env.call(t, http.MethodPost, "/tick", []byte(`{"scope":""}`))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", recorder.Code, recorder.Body.String())
	}
	payload := decodeBody(t, recorder)
	if payload["ok"] != true {
		t.Fatalf("ok = %v", payload["ok"])
	}
	if tickID, _ := payload["tickId"].(string); tickID == "" {
		t.Fatalf("tickId = %v", payload["tickId"])
	}
	for _, field := range []string{"transitions", "conflicts", "errors"} {
		if _, ok := payload[field].([]any); !ok {
			t.Fatalf("%s = %v (want array)", field, payload[field])
		}
	}
}

// TestTickUnchangedSkipsSave verifies a no-op tick does not create entities.json.
func TestTickUnchangedSkipsSave(t *testing.T) {
	env := newTestEnv(t, Options{})
	entitiesPath := env.dataDir + "/entities.json"
	recorder := env.call(t, http.MethodPost, "/tick", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", recorder.Code, recorder.Body.String())
	}
	if _, err := os.Stat(entitiesPath); !os.IsNotExist(err) {
		t.Fatalf("unchanged tick wrote entities.json: %v", err)
	}
}

// TestTickBusyImmediate409 holds the shared gate (as an in-flight MCP tick
// would) and expects /tick to refuse immediately instead of queueing. A
// delayed safety release bounds the test: a regression that blocks on Lock()
// returns after the release and fails the elapsed check instead of hanging.
func TestTickBusyImmediate409(t *testing.T) {
	env := newTestEnv(t, Options{})
	release := holdStateGate(t, env)
	safety := time.AfterFunc(time.Second, release)
	defer safety.Stop()

	started := time.Now()
	recorder := env.call(t, http.MethodPost, "/tick", []byte(`{}`))
	elapsed := time.Since(started)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d (%s)", recorder.Code, recorder.Body.String())
	}
	if code := errorCode(t, decodeBody(t, recorder)); code != CODE_TICK_BUSY {
		t.Fatalf("code = %s", code)
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("/tick 阻塞了 %s，应立即 409（排队回归）", elapsed)
	}
	release()

	second := env.call(t, http.MethodPost, "/tick", []byte(`{}`))
	if second.Code != http.StatusOK {
		t.Fatalf("after release status = %d (%s)", second.Code, second.Body.String())
	}
}

// TestTickSaveFailureIsDirty forces a save failure and expects 500 dirty:true.
//
// 注入方式随存储实现变过两次：chmod 对 root 无效；放一个 entities.json.tmp
// 目录曾能卡住 atomicWrite，但现在写盘走 vfs.FS 的 CreateTemp + Rename，
// 临时名随机、目标是一次 rename 覆盖。所以改成把目标路径本身变成目录——
// rename 到一个已存在的目录必然失败，与运行身份无关。
func TestTickSaveFailureIsDirty(t *testing.T) {
	env := newTestEnv(t, Options{})
	env.addTransitionRule(t)
	blocker := filepath.Join(env.dataDir, "entities.json")
	if err := os.Remove(blocker); err != nil && !os.IsNotExist(err) {
		t.Fatalf("clear entity file: %v", err)
	}
	if err := os.MkdirAll(blocker, 0o755); err != nil {
		t.Fatalf("mkdir blocker: %v", err)
	}

	recorder := env.call(t, http.MethodPost, "/tick", []byte(`{}`))
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d (%s)", recorder.Code, recorder.Body.String())
	}
	payload := decodeBody(t, recorder)
	if payload["dirty"] != true {
		t.Fatalf("dirty = %v", payload["dirty"])
	}
	if payload["ok"] != false {
		t.Fatalf("ok = %v", payload["ok"])
	}
	if tickID, _ := payload["tickId"].(string); tickID == "" {
		t.Fatalf("tickId missing on dirty response")
	}
}

// TestShuttingDownReturns503 checks the shutdown gate.
func TestShuttingDownReturns503(t *testing.T) {
	env := newTestEnv(t, Options{})
	env.server.closing.Store(true)
	recorder := env.call(t, http.MethodGet, "/health", nil)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d (%s)", recorder.Code, recorder.Body.String())
	}
	if code := errorCode(t, decodeBody(t, recorder)); code != CODE_SHUTTING_DOWN {
		t.Fatalf("code = %s", code)
	}
}

// TestTickRejectsOversizedBody checks the 64 KiB request limit.
func TestTickRejectsOversizedBody(t *testing.T) {
	env := newTestEnv(t, Options{})
	body := make([]byte, MAX_BODY_BYTES+1)
	for index := range body {
		body[index] = ' '
	}
	recorder := env.call(t, http.MethodPost, "/tick", body)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d (%s)", recorder.Code, recorder.Body.String())
	}
}

// TestTickUsesSharedRunTick verifies the control tick drives the same engine as
// the MCP tool (a transition rule writes the entity state).
func TestTickUsesSharedRunTick(t *testing.T) {
	env := newTestEnv(t, Options{})
	env.addTransitionRule(t)
	recorder := env.call(t, http.MethodPost, "/tick", []byte(`{"scope":"角色基础[*]"}`))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", recorder.Code, recorder.Body.String())
	}
	payload := decodeBody(t, recorder)
	transitions, _ := payload["transitions"].([]any)
	if len(transitions) == 0 {
		t.Fatalf("transitions = %v", payload["transitions"])
	}
	value, err := env.runtime.Store.Get("猫猫").Get("状态.控制测试")
	if err != nil || value != "已触发" {
		t.Fatalf("state = %v (%v)", value, err)
	}
}

// TestTickAdvancesWorldClock covers the DSH bridge's active-clock request:
// advanceMinutes moves 世界.环境.当前时间 before rules run and is echoed back;
// out-of-range values are rejected without touching the clock.
func TestTickAdvancesWorldClock(t *testing.T) {
	env := newTestEnv(t, Options{})
	if _, err := env.runtime.Store.Create("世界", "世界", map[string]any{
		"环境": map[string]any{"当前时间": "2026-08-05T17:00:00+08:00", "当前月份": 8},
		"状态": map[string]any{"阶段": "下午"},
	}, nil); err != nil {
		t.Fatalf("create world: %v", err)
	}

	recorder := env.call(t, http.MethodPost, "/tick", []byte(`{"scope":"","advanceMinutes":10}`))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", recorder.Code, recorder.Body.String())
	}
	payload := decodeBody(t, recorder)
	if got := payload["worldTime"]; got != "2026-08-05T17:10:00+08:00" {
		t.Fatalf("worldTime = %v", got)
	}
	if got := payload["advanceMinutes"]; got != float64(10) {
		t.Fatalf("advanceMinutes = %v", got)
	}
	world := env.runtime.Store.Get("世界")
	phase, err := world.Get("状态.阶段")
	if err != nil || phase != "下午" {
		t.Fatalf("phase = %v (%v)", phase, err)
	}

	bad := env.call(t, http.MethodPost, "/tick", []byte(`{"scope":"","advanceMinutes":-1}`))
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("negative advance status = %d, want 400", bad.Code)
	}
	tooBig := env.call(t, http.MethodPost, "/tick", []byte(`{"scope":"","advanceMinutes":2000}`))
	if tooBig.Code != http.StatusBadRequest {
		t.Fatalf("too-large advance status = %d, want 400", tooBig.Code)
	}
	if time, _ := world.Get("环境.当前时间"); time != "2026-08-05T17:10:00+08:00" {
		t.Fatalf("clock changed by a rejected request: %v", time)
	}
}
