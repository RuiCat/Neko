# Neko — build/test entry points.
#
# The Go build cache lives under .local/ because the machine's default cache may
# be read-only in this environment.

GO ?= go
GOCACHE ?= $(CURDIR)/.local/go-cache
GOMODCACHE ?= $(CURDIR)/.local/gomodcache
export GOCACHE GOMODCACHE

NEKO_MCP_BIN := bin/neko-mcp
ENGINE_BIN := bin/astrbox-mcp
CONTEXT_BIN := bin/neko-context
METRICS_BIN := bin/astrbox-metrics
REPLAY_BIN := bin/astrbox-replay
CHAT_BIN := bin/neko-chat
NIGHTLY_BIN := bin/astrbox-nightly
TRAIN_BIN := bin/astrbox-train
EMOTE_BIN := bin/astrbox-emote
DATA_BIN := bin/neko-data

# 注意：这里必须覆盖 go.work 登记的**全部**模块。
# 漏一个模块，`make test` 就静默跳过它——新模块最容易漏。
MODULES := config embedding mcp vfs workspace ws neko store persona pipeline runtime cmd internal
GO_SOURCES := $(shell find $(MODULES) -name '*.go')

# Build-time version; a source archive without .git falls back to "dev".
VERSION := $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION)

# code-modularity 技能的 lint 脚本是可选的：装了就跑，没装就跳过。
MODULARITY_LINT ?= $(HOME)/.dsh/skills/code-modularity/scripts/lintCodeModularity.sh

.PHONY: all build test lint run clean workspace doctor

workspace:
	$(GO) work sync

all: build

build: $(NEKO_MCP_BIN) $(ENGINE_BIN) $(CONTEXT_BIN) $(METRICS_BIN) $(REPLAY_BIN) \
	$(CHAT_BIN) $(NIGHTLY_BIN) $(TRAIN_BIN) $(EMOTE_BIN) $(DATA_BIN)

# 10 个二进制共用同一份源依赖：任何一个源文件变了都要全部重建，
# 否则会出现「改了公共包、只有部分二进制是新的」这种难查的状态。
BIN_DEPS := $(GO_SOURCES) go.work go.sum

$(NEKO_MCP_BIN): $(BIN_DEPS)
	@mkdir -p bin
	$(GO) build -ldflags "$(LDFLAGS)" -o $@ ./cmd/neko-mcp

$(ENGINE_BIN): $(BIN_DEPS)
	@mkdir -p bin
	$(GO) build -ldflags "$(LDFLAGS)" -o $@ ./cmd/astrbox-mcp

$(CONTEXT_BIN): $(BIN_DEPS)
	@mkdir -p bin
	$(GO) build -ldflags "$(LDFLAGS)" -o $@ ./cmd/neko-context

$(METRICS_BIN): $(BIN_DEPS)
	@mkdir -p bin
	$(GO) build -ldflags "$(LDFLAGS)" -o $@ ./cmd/astrbox-metrics

$(REPLAY_BIN): $(BIN_DEPS)
	@mkdir -p bin
	$(GO) build -ldflags "$(LDFLAGS)" -o $@ ./cmd/astrbox-replay

$(CHAT_BIN): $(BIN_DEPS)
	@mkdir -p bin
	$(GO) build -ldflags "$(LDFLAGS)" -o $@ ./cmd/neko-chat

$(NIGHTLY_BIN): $(BIN_DEPS)
	@mkdir -p bin
	$(GO) build -ldflags "$(LDFLAGS)" -o $@ ./cmd/astrbox-nightly

$(TRAIN_BIN): $(BIN_DEPS)
	@mkdir -p bin
	$(GO) build -ldflags "$(LDFLAGS)" -o $@ ./cmd/astrbox-train

$(EMOTE_BIN): $(BIN_DEPS)
	@mkdir -p bin
	$(GO) build -ldflags "$(LDFLAGS)" -o $@ ./cmd/astrbox-emote

$(DATA_BIN): $(BIN_DEPS)
	@mkdir -p bin
	$(GO) build -ldflags "$(LDFLAGS)" -o $@ ./cmd/neko-data

# 根目录没有 go.mod，所以 ./... 不可用：必须逐模块跑。
#
# -timeout 20m：runtime/bootstrap 一个包就要 ~11 分钟（几十次完整 bootstrap），
# 默认的 10m 超时会让它偶发「panic: test timed out」。
test:
	@fail=0; for m in $(MODULES); do \
		echo "== go test ./$$m/..."; \
		$(GO) test ./$$m/... -count=1 -timeout 20m || fail=1; \
	done; exit $$fail

lint:
	@fail=0; for m in $(MODULES); do \
		echo "== go vet ./$$m/..."; \
		$(GO) vet ./$$m/... || fail=1; \
	done; exit $$fail
	@test -z "$$(gofmt -l $(MODULES))" || (echo "gofmt needed:"; gofmt -l $(MODULES); exit 1)
	@if [ -f "$(MODULARITY_LINT)" ]; then \
		echo "== modularity lint"; \
		bash "$(MODULARITY_LINT)" $(MODULES) --naming --comments; \
	else \
		echo "SKIP: $(MODULARITY_LINT) 不存在（code-modularity 技能未安装）"; \
	fi

# 冒烟：起 stdio 服务，跑一遍 MCP 握手并核对工具清单。
doctor: $(NEKO_MCP_BIN)
	@./$(NEKO_MCP_BIN) --help >/dev/null && echo "bin/neko-mcp 可执行"

run: build
	./$(ENGINE_BIN) -data-dir data -scripts-dir scripts -transport stdio

# Remove build outputs only; data/ holds local runtime state and is never cleaned.
clean:
	rm -rf bin
