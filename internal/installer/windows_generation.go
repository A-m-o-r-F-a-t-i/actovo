package installer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/updateengine"
)

func stageWindowsPayload(request Request, journal *rollbackJournal) (stagedInstall, error) {
	if err := snapshotWindowsPublicAccess(request, journal); err != nil {
		return stagedInstall{}, err
	}
	layout, err := updateengine.NewWindowsLayout(request.InstallRoot)
	if err != nil {
		return stagedInstall{}, err
	}
	// 必须在 target trial pointer 发布之前记录旧 Core/Tunnel 运行态，否则 status 会解析到
	// 新 generation，失败回滚时就无法知道是否应重启 known-good source。
	if err := snapshotWindowsRuntimeState(request, journal); err != nil {
		return stagedInstall{}, err
	}
	// Windows generation 只能有一个事务 owner：
	// 升级走 Update Engine，首次发布走 Setup bootstrap 或下面的 publish。
	// 已有 active-version / generation 时 Installer 只附着或做 same-version repair 重建，
	// 禁止再删再写同一目录而不留恢复路径。
	if strings.TrimSpace(request.PayloadDir) == "" || windowsGenerationAlreadyOwned(request) {
		if repairWindowsRestageRequired(request) {
			return repairWindowsGeneration(request, journal, layout)
		}
		return attachWindowsGeneration(request, journal, layout)
	}
	return publishWindowsGeneration(request, journal, layout)
}

func windowsGenerationAlreadyOwned(request Request) bool {
	// 只有 committed pointer 且它已经是本次目标版本时，Installer 才能附着。
	// 不同版本升级必须由 Installer 自己发布 target trial + source fallback，不能先让
	// Update Engine 把 target committed 后再继续 OS adapter，否则后续失败无法原子回退。
	active := windowsCommittedGeneration(request)
	if active == "" {
		return false
	}
	target := updateengine.NormalizeVersion(request.Version)
	return target == "" || updateengine.NormalizeVersion(active) == target
}

// repairWindowsRestageRequired 判断 same-version repair 是否要由引擎重建 generation 内容。
// attach 只复用旧内容，无法把新 payload 的修复发布进同版本 generation；此时必须重建，
// 但 pointer 保持 committed 不动，事务边界只是 generation 目录内容。
func repairWindowsRestageRequired(request Request) bool {
	if strings.TrimSpace(request.PayloadDir) == "" {
		return false
	}
	target := updateengine.NormalizeVersion(request.Version)
	if target == "" || target == "vunknown" || target == "vdev" {
		return false
	}
	active := windowsCommittedGeneration(request)
	return active != "" && updateengine.NormalizeVersion(active) == target
}

// copyWindowsGenerationPayload 把 payload 里的 immutable generation 内容拷进 staging 目录。
// publish 与 same-version repair 重建共用同一份内容契约。
func copyWindowsGenerationPayload(payload, staging string) error {
	copies := []struct{ src, dst string }{
		{filepath.Join(payload, "actovo.exe"), filepath.Join(staging, updateengine.GenerationCoreName)},
		{filepath.Join(payload, "ACTOVO.Workbench.exe"), filepath.Join(staging, updateengine.GenerationTrayName)},
		{filepath.Join(payload, "actovo-arbiter.exe"), filepath.Join(staging, updateengine.GenerationArbiterName)},
	}
	for _, item := range copies {
		if !fileExists(item.src) {
			return fmt.Errorf("payload 缺少 %s", filepath.Base(item.src))
		}
		if err := copyTree(item.src, item.dst, 0o755); err != nil {
			return err
		}
	}
	skillsSrc := filepath.Join(payload, "share", "agentdock", "core-skills")
	if dirExists(skillsSrc) {
		if err := copyTree(skillsSrc, filepath.Join(staging, "core-skills"), 0o644); err != nil {
			return err
		}
	}
	wslSrc := filepath.Join(payload, "wsl-helper")
	if dirExists(wslSrc) {
		if err := copyTree(wslSrc, filepath.Join(staging, "wsl-helper"), 0o755); err != nil {
			return err
		}
	}
	return nil
}

// repairWindowsGeneration 用 payload 内容重建与 committed pointer 同版本的 generation。
// 与 publishWindowsGeneration 的差别：pointer 已 committed 且指向同一版本，绝不能把
// committed pointer 改写成 trial；journal Snapshot 记录旧内容，崩溃恢复时把 known-good
// 内容拷回来。目录替换与旧版 PowerShell `.repair-backup` 语义一致，只是回滚证据改由
// engine journal 持有。
func repairWindowsGeneration(request Request, journal *rollbackJournal, layout updateengine.WindowsLayout) (stagedInstall, error) {
	if err := layout.EnsureBase(); err != nil {
		return stagedInstall{}, err
	}
	version := updateengine.NormalizeVersion(request.Version)
	staging, err := os.MkdirTemp(layout.VersionsDir(), ".repair-"+version+"-")
	if err != nil {
		return stagedInstall{}, err
	}
	defer os.RemoveAll(staging) // Never reuse a directory left by an interrupted attempt.
	if err := copyWindowsGenerationPayload(request.PayloadDir, staging); err != nil {
		return stagedInstall{}, err
	}
	generation := layout.GenerationDir(version)
	if err := journal.Snapshot(generation); err != nil {
		return stagedInstall{}, err
	}
	if err := replaceGenerationDirectory(staging, generation); err != nil {
		return stagedInstall{}, err
	}
	staged := stagedInstall{
		Binary:        layout.GenerationCore(version),
		WindowsLayout: &layout,
		GenerationDir: generation,
		Journal:       journal,
	}
	if skillDir := filepath.Join(generation, "core-skills"); dirExists(skillDir) {
		staged.SkillBundle = skillDir
	}
	return staged, nil
}

func publishWindowsGeneration(request Request, journal *rollbackJournal, layout updateengine.WindowsLayout) (stagedInstall, error) {
	if err := layout.EnsureBase(); err != nil {
		return stagedInstall{}, err
	}
	version := request.Version
	if version == "" {
		version = updateengine.NormalizeVersion("0.0.0")
	}
	staging, err := os.MkdirTemp(layout.VersionsDir(), ".bootstrap-"+version+"-")
	if err != nil {
		return stagedInstall{}, err
	}
	defer os.RemoveAll(staging) // Also clean up failures before publication.
	payload := request.PayloadDir
	if err := copyWindowsGenerationPayload(payload, staging); err != nil {
		return stagedInstall{}, err
	}
	generation := layout.GenerationDir(version)
	if err := journal.Snapshot(generation); err != nil {
		return stagedInstall{}, err
	}
	if err := replaceGenerationDirectory(staging, generation); err != nil {
		return stagedInstall{}, err
	}
	if err := journal.NoteCreated(generation); err != nil {
		return stagedInstall{}, err
	}
	staged := stagedInstall{
		Binary:        layout.GenerationCore(version),
		WindowsLayout: &layout,
		GenerationDir: generation,
		Journal:       journal,
	}
	if skillDir := filepath.Join(generation, "core-skills"); dirExists(skillDir) {
		staged.SkillBundle = skillDir
	}
	// Installer 是本次 target generation 的唯一事务 owner。已有 committed source 时把它
	// 写进 fallback，外层 Task/Registry 适配器即使在 Engine commit 之后失败，也能依据
	// TransactionID 把 pointer 原子恢复到 known-good source。
	activePath := filepath.Join(request.InstallRoot, "active-version.json")
	fallbackVersion := ""
	if store, err := updateengine.NewStore(request.InstallRoot); err == nil {
		if active, err := store.ReadActive(); err == nil && active.State == updateengine.StateCommitted {
			fallbackVersion = active.ActiveVersion
		}
	}
	if err := journal.Snapshot(activePath); err != nil {
		return stagedInstall{}, err
	}
	if err := writeWindowsActivePointer(request.InstallRoot, updateengine.ActiveVersion{
		SchemaVersion:   updateengine.SchemaVersion,
		ActiveVersion:   version,
		FallbackVersion: fallbackVersion,
		State:           updateengine.StateTrial,
		TransactionID:   journal.TransactionID,
	}); err != nil {
		return stagedInstall{}, err
	}
	return staged, nil
}

func attachWindowsGeneration(request Request, journal *rollbackJournal, layout updateengine.WindowsLayout) (stagedInstall, error) {
	if err := layout.EnsureBase(); err != nil {
		return stagedInstall{}, err
	}
	version := strings.TrimSpace(request.Version)
	if version == "" {
		if store, err := updateengine.NewStore(request.InstallRoot); err == nil {
			if active, err := store.ReadActive(); err == nil {
				version = active.ActiveVersion
			}
		}
	}
	if version == "" {
		version = existingVersion(request)
	}
	core := ""
	generation := ""
	if version != "" {
		generation = layout.GenerationDir(version)
		if fileExists(layout.GenerationCore(version)) {
			core = layout.GenerationCore(version)
		}
	}
	if core == "" && fileExists(strings.TrimSpace(request.BinaryPath)) {
		core = request.BinaryPath
	}
	if core == "" && fileExists(layout.CoreShim()) {
		core = layout.CoreShim()
	}
	if core == "" {
		return stagedInstall{}, fmt.Errorf("找不到已安装的 Windows generation 或 shim")
	}
	staged := stagedInstall{
		Binary:        core,
		WindowsLayout: &layout,
		GenerationDir: generation,
		Journal:       journal,
	}
	if skillDir := filepath.Join(generation, "core-skills"); dirExists(skillDir) {
		staged.SkillBundle = skillDir
	}
	return staged, nil
}
