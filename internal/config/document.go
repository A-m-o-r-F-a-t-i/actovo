package config

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/atomicfile"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/filelock"
)

const MaxSettingsBytes = 512 << 10

var settingsRevisionLine = regexp.MustCompile(`(?m)^[\t ]*revision[\t ]*=[\t ]*[0-9]+(?:[\t ]|#[^\r\n]*)*\r?$`)

type Document struct {
	Path            string   `json:"path"`
	Revision        string   `json:"revision"`
	TOML            string   `json:"toml"`
	HotReloadFields []string `json:"hot_reload_fields"`
}

func (service FileService) Document() (Document, error) {
	raw, err := service.read()
	if err != nil {
		return Document{}, err
	}
	revision := sha256.Sum256(raw)
	return Document{
		Path: service.Path, TOML: string(raw), Revision: hex.EncodeToString(revision[:]),
		HotReloadFields: []string{"peer_monitor.enabled", "peer_monitor.peers", "peer_monitor.credentials", "recall.credentials"},
	}, nil
}

func (service FileService) DecodeDocument(document Document) (FileSettings, error) {
	return service.decode([]byte(document.TOML))
}

func (service FileService) SaveDocument(ctx context.Context, expectedRevision, toml string) (Document, error) {
	if len(toml) > MaxSettingsBytes {
		return Document{}, errors.New("TOML settings exceed the size limit")
	}
	release, err := filelock.Acquire(ctx, service.Path+".lock")
	if err != nil {
		return Document{}, err
	}
	defer release()
	current, err := service.Document()
	if err != nil {
		return Document{}, err
	}
	if current.Revision != expectedRevision {
		return Document{}, ErrSettingsConflict
	}
	previous, err := service.decode([]byte(current.TOML))
	if err != nil {
		return Document{}, err
	}
	settings, err := service.decode([]byte(toml))
	if err != nil {
		return Document{}, err
	}
	settings.Revision = previous.Revision + 1
	if _, err = service.RuntimeConfig(settings); err != nil {
		return Document{}, err
	}
	line := []byte("revision = " + strconv.FormatUint(settings.Revision, 10))
	raw := []byte(toml)
	location := settingsRevisionLine.FindIndex(raw)
	if location == nil {
		raw = append(append(line, '\n'), raw...)
	} else {
		comment := bytes.IndexByte(raw[location[0]:location[1]], '#')
		if comment >= 0 {
			line = append(append(line, ' '), raw[location[0]+comment:location[1]]...)
		}
		raw = bytes.Join([][]byte{raw[:location[0]], line, raw[location[1]:]}, nil)
	}
	verified, err := service.decode(raw)
	if err != nil {
		return Document{}, err
	}
	if verified.Revision != settings.Revision {
		return Document{}, fmt.Errorf("revision must appear as a top-level TOML key")
	}
	if err = atomicfile.Write(service.Path, raw, 0600); err != nil {
		return Document{}, err
	}
	return service.Document()
}
