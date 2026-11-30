package media

import (
	"net/http"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/workspace"
)

type CommandEnv func(extra map[string]string) ([]string, error)

type Service struct {
	cfg                     config.Config
	ws                      *workspace.Workspace
	commandEnv              CommandEnv
	connectorDownloadClient func() *http.Client
}

func New(cfg config.Config, ws *workspace.Workspace, commandEnv CommandEnv) *Service {
	return &Service{
		cfg:                     cfg,
		ws:                      ws,
		commandEnv:              commandEnv,
		connectorDownloadClient: newConnectorDownloadClient,
	}
}
