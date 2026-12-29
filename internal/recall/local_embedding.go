package recall

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const maxLocalEmbeddingInputBytes = 8192
const maxLocalEmbeddingResponseBytes = 4 << 20

type localEmbeddingAPI struct {
	url, name string
	client    *http.Client
}

func newLocalEmbeddingModel(endpoint, name string) (*embeddingModel, error) {
	target, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") || target.User != nil ||
		target.RawQuery != "" || target.Fragment != "" || target.Path != "/v1/embeddings" {
		return nil, errors.New("Recall embedding_url must be a local HTTP(S) /v1/embeddings URL")
	}
	ip := net.ParseIP(target.Hostname())
	if ip == nil || !ip.IsLoopback() {
		return nil, errors.New("Recall embedding_url requires a loopback IP address")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("Recall embedding_model is required with embedding_url")
	}
	client := &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{IdleConnTimeout: 15 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	digest := sha256.Sum256([]byte("local-embedding\x00" + target.String() + "\x00" + name))
	return &embeddingModel{id: fmt.Sprintf("%x", digest), localAPI: &localEmbeddingAPI{url: target.String(), name: name, client: client}}, nil
}

func (api *localEmbeddingAPI) encode(ctx context.Context, texts []string) ([][]float64, error) {
	input := make([]string, len(texts))
	for i, text := range texts {
		end := min(len(text), maxLocalEmbeddingInputBytes)
		for end < len(text) && !utf8.RuneStart(text[end]) {
			end--
		}
		input[i] = text[:end]
	}
	payload, err := json.Marshal(struct {
		Model string   `json:"model"`
		Input []string `json:"input"`
	}{api.name, input})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, api.url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := api.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Recall local embeddings request failed: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Recall local embeddings returned HTTP %d", res.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxLocalEmbeddingResponseBytes+1))
	if err != nil || len(raw) > maxLocalEmbeddingResponseBytes {
		return nil, errors.New("Recall local embeddings response could not be read within 4 MiB")
	}
	var result struct {
		Data []struct {
			Index  int       `json:"index"`
			Vector []float64 `json:"embedding"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &result) != nil || len(result.Data) != len(texts) {
		return nil, errors.New("Recall local embeddings returned an invalid batch")
	}
	vectors := make([][]float64, len(texts))
	dimensions := len(result.Data[0].Vector)
	for _, item := range result.Data {
		if item.Index < 0 || item.Index >= len(vectors) || vectors[item.Index] != nil ||
			dimensions < 2 || dimensions > 4096 || len(item.Vector) != dimensions {
			return nil, errors.New("Recall local embeddings returned invalid indices or dimensions")
		}
		vector := normalizeEmbedding(item.Vector)
		if vector == nil {
			return nil, errors.New("Recall local embeddings returned an invalid vector")
		}
		vectors[item.Index] = vector
	}
	return vectors, nil
}
