// emoteDir.go resolves the emote library directory the emote_find tool reads.
// The library is machine-local data (gitignored, >1GB), so it is never copied
// into the runtime tree: the path comes from configuration instead.
package bootstrap

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/RuiCat/Neko/config"
)

// resolveEmoteDir picks the emote library directory. Precedence:
//
//  1. Options.EmoteDir (the -emote-dir flag; used as given),
//  2. $ASTRBOX_EMOTE_DIR,
//  3. config.json's emote_dir; a relative value resolves against the config
//     file's directory, so repo-local "data/emotes" keeps working when the
//     service starts from the repository root,
//  4. empty, which lets the emote package fall back to its legacy default.
//
// resolveEmoteDir 决定表情库目录，优先级：
//
//	-emote-dir 参数 > $ASTRBOX_EMOTE_DIR > config.emote_dir > 共享文件夹下的 emotes/
//
// 最后一档是新增的：表情是共享资产，默认就该住在共享文件夹里。
// 早先这里回落到 emote 包的旧默认（~/data/catworkspace/emotes），
// 那个路径对上共享文件夹建的库一无所知，于是 emote_find 报「索引缺失」。
func resolveEmoteDir(options Options, domainConfig config.Config, dataDir string) string {
	if value := strings.TrimSpace(options.EmoteDir); value != "" {
		return value
	}
	if value := strings.TrimSpace(os.Getenv("ASTRBOX_EMOTE_DIR")); value != "" {
		return value
	}
	value := strings.TrimSpace(domainConfig.EmoteDir)
	if value == "" {
		// 共享文件夹下的 emotes/。sidecar 目录名跟随存储后端：
		// sqlite 是 <db>.files，json 就是数据目录本身。
		if shared := sharedRoot(dataDir, options.StoreKind); shared != "" {
			return filepath.Join(shared, "emotes")
		}
		return ""
	}
	if filepath.IsAbs(value) {
		return value
	}
	base := "."
	if path := strings.TrimSpace(options.ConfigPath); path != "" {
		base = filepath.Dir(path)
	}
	return filepath.Join(base, value)
}

// sharedRoot 返回共享文件夹的 OS 路径。
//
// 与 Runtime 里 workspace.Roots.Shared 指向同一处：
// sqlite 后端的侧车目录 = <dataDir>/world.files；json 后端就是 dataDir。
func sharedRoot(dataDir, storeKind string) string {
	dataDir = strings.TrimSpace(dataDir)
	if dataDir == "" {
		return ""
	}
	if strings.EqualFold(strings.TrimSpace(storeKind), "sqlite") {
		return filepath.Join(dataDir, "world.files", "shared")
	}
	return filepath.Join(dataDir, "shared")
}
