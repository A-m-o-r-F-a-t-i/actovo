package recall

import "github.com/A-m-o-r-F-a-t-i/actovo/internal/config"

type ConfigProvider func() config.Config

type Service struct {
	config ConfigProvider
}

func New(configProvider ConfigProvider) *Service {
	return &Service{config: configProvider}
}

const (
	MaxPrivateNoteSearchResults = maxPrivateNoteSearchResults
	MaxPrivateNoteReadBytes     = maxPrivateNoteReadBytes
)
