package peer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	wire "github.com/A-m-o-r-F-a-t-i/actovo/protocol/peer"
)

const maxPeerResponseBytes = 2 << 20

type responseStatusError int

func (e responseStatusError) Error() string   { return fmt.Sprintf("peer returned HTTP %d", int(e)) }
func (e responseStatusError) StatusCode() int { return int(e) }

func (s *Service) currentSettings() config.PeerMonitorSettings {
	if s.settingsFile == "" {
		return s.settings
	}
	file, err := (config.FileService{Path: s.settingsFile}).Load()
	if err != nil {
		return config.PeerMonitorSettings{}
	}
	return file.PeerMonitor
}

func (s *Service) Enabled() bool { return s.currentSettings().Enabled }

func (s *Service) Peers() []config.PeerEndpoint {
	settings := s.currentSettings()
	if !settings.Enabled {
		return nil
	}
	return settings.Peers
}

func (s *Service) FetchSummary(ctx context.Context, id string) (wire.Summary, error) {
	var summary wire.Summary
	err := s.fetch(ctx, id, http.MethodGet, "/api/peer/v1/summary", nil, nil, &summary)
	if err == nil && summary.ProtocolVersion != wire.Version {
		err = errors.New("peer protocol version mismatch")
	}
	return summary, err
}

func (s *Service) FetchTasks(ctx context.Context, id string, query url.Values) (wire.TaskPage, error) {
	var page wire.TaskPage
	err := s.fetch(ctx, id, http.MethodGet, "/api/peer/v1/devices/self/tasks", query, nil, &page)
	return page, err
}

func (s *Service) FetchConversation(ctx context.Context, id, conversationID string) (wire.Conversation, error) {
	var result wire.Conversation
	err := s.fetch(ctx, id, http.MethodGet, "/api/peer/v1/conversations/"+url.PathEscape(conversationID), nil, nil, &result)
	return result, err
}

func (s *Service) FetchCalls(ctx context.Context, id, conversationID string, query url.Values) (wire.ConversationCalls, error) {
	var result wire.ConversationCalls
	err := s.fetch(ctx, id, http.MethodGet, "/api/peer/v1/conversations/"+url.PathEscape(conversationID)+"/calls", query, nil, &result)
	return result, err
}

func (s *Service) SubmitInsertion(ctx context.Context, id, taskID string, input wire.Insertion) (wire.InsertionReceipt, error) {
	var result wire.InsertionReceipt
	err := s.fetch(ctx, id, http.MethodPost, "/api/peer/v1/tasks/"+url.PathEscape(taskID)+"/insertions", nil, input, &result)
	return result, err
}

func (s *Service) FetchInsertionStatus(ctx context.Context, id, taskID string, query url.Values) (wire.InsertionReceipt, error) {
	var result wire.InsertionReceipt
	err := s.fetch(ctx, id, http.MethodGet, "/api/peer/v1/tasks/"+url.PathEscape(taskID)+"/insertions", query, nil, &result)
	return result, err
}

func (s *Service) fetch(ctx context.Context, id, method, route string, query url.Values, body, output any) error {
	endpoints := s.Peers()
	var endpoint *config.PeerEndpoint
	for i := range endpoints {
		if endpoints[i].ID == id {
			endpoint = &endpoints[i]
			break
		}
	}
	if endpoint == nil {
		return errors.New("unknown peer")
	}
	target, err := url.Parse(endpoint.URL)
	if err != nil || target.Hostname() == "" || target.User != nil || target.RawQuery != "" || target.Fragment != "" {
		return errors.New("invalid peer endpoint")
	}
	var certificates []byte
	if endpoint.TrustCertificateFile != "" {
		raw, err := s.Credential(endpoint.TrustCertificateFile)
		if err != nil {
			return fmt.Errorf("read peer trust certificate: %w", err)
		}
		certificates = []byte(raw)
	}
	client, err := PinnedHTTPClient(target, endpoint.Fingerprint, certificates)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	token, err := s.Credential(endpoint.TokenFile)
	if err != nil || token == "" {
		return errors.New("peer credential unavailable")
	}
	target.RawPath = strings.TrimRight(target.EscapedPath(), "/") + route
	target.Path, err = url.PathUnescape(target.RawPath)
	if err != nil {
		return err
	}
	target.RawQuery = query.Encode()
	var input io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		input = bytes.NewReader(raw)
	}
	request, err := http.NewRequestWithContext(ctx, method, target.String(), input)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return responseStatusError(response.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(response.Body, maxPeerResponseBytes)).Decode(output)
}

func PinnedHTTPClient(target *url.URL, fingerprint string, trustedCertificates []byte) (*http.Client, error) {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	switch target.Scheme {
	case "http":
		if !net.ParseIP(target.Hostname()).IsLoopback() && target.Hostname() != "localhost" {
			return nil, errors.New("non-loopback peers require HTTPS")
		}
	case "https":
		fingerprint = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(fingerprint), ":", ""))
		pin, err := hex.DecodeString(fingerprint)
		if err != nil || len(pin) != sha256.Size {
			return nil, errors.New("HTTPS peer certificate fingerprint is required")
		}
		if len(trustedCertificates) != 0 {
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(trustedCertificates) {
				return nil, errors.New("no PEM certificates found in the peer trust file")
			}
			tlsConfig.RootCAs = pool
		}
		tlsConfig.VerifyConnection = func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return errors.New("peer returned no TLS certificate")
			}
			certificate := state.PeerCertificates[0]
			actual := sha256.Sum256(certificate.Raw)
			if subtle.ConstantTimeCompare(actual[:], pin) != 1 {
				return errors.New("peer certificate fingerprint changed")
			}
			return nil
		}
	default:
		return nil, errors.New("unsupported peer transport")
	}
	return &http.Client{
		Transport: &http.Transport{TLSClientConfig: tlsConfig},
		Timeout:   10 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}
