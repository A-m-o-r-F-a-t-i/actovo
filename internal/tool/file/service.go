package file

import (
	"context"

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

func New(ws *workspace.Workspace, resolveSkillResource SkillResourceResolver, commandEnv CommandEnv) *Service {
	return &Service{ws: ws, resolveSkillResource: resolveSkillResource, commandEnv: commandEnv}
}

const (
	maxTextFileReadBytes = 32 << 20
	MaxTextOutputBytes   = 4 << 20
	maxTextOutputBytes   = MaxTextOutputBytes
)
