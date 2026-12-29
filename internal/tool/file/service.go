package file

import (
	"context"
	"path/filepath"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/snapshot"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/workspace"
)

type SkillResourceResolver func(ctx context.Context, raw string) (absolutePath, displayPath string, release func(), err error)
type CommandEnv func(skillName string, extra map[string]string) ([]string, error)

type Service struct {
	ws                   *workspace.Workspace
	resolveSkillResource SkillResourceResolver
	commandEnv           CommandEnv
	undo                 *snapshot.UndoStore
}

// SetUndoStore 绑定当前 Core 的持久化撤销历史。
func (svc *Service) SetUndoStore(store *snapshot.UndoStore) {
	svc.undo = store
}

// ReplaceWorkspaceFile 使用文件工具共用的路径锁提交二进制文档及撤销记录。
func (svc *Service) ReplaceWorkspaceFile(ctx context.Context, root, relative, operation string, before, after []byte) (snapshot.UndoEntry, bool, error) {
	release, err := acquirePatchPaths(ctx, []string{filepath.Join(root, relative)})
	if err != nil {
		return snapshot.UndoEntry{}, false, err
	}
	defer release()
	binding := activity.FromContext(ctx)
	return svc.undo.ReplaceFile(ctx, binding.ConversationID, binding.CallID, root, operation, relative, before, after)
}

func New(ws *workspace.Workspace, resolveSkillResource SkillResourceResolver, commandEnv CommandEnv) *Service {
	return &Service{ws: ws, resolveSkillResource: resolveSkillResource, commandEnv: commandEnv}
}

const (
	maxTextFileReadBytes = 32 << 20
	MaxTextOutputBytes   = 4 << 20
	maxTextOutputBytes   = MaxTextOutputBytes
)
