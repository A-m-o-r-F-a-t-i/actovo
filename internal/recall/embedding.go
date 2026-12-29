package recall

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/filelock"
)

const maxEmbeddingModelBytes = 64 << 20
const maxEmbeddingDimensions = 512
const maxEmbeddingWords = 250000
const embeddingBatchSize = 16
const createEmbeddingTable = "CREATE TABLE IF NOT EXISTS entry_embeddings (id TEXT PRIMARY KEY, revision INTEGER NOT NULL, model TEXT NOT NULL, vector BLOB NOT NULL)"

type embeddingModel struct {
	id         string
	dimensions int
	words      map[string][]float32
	localAPI   *localEmbeddingAPI
}

type embeddingState struct {
	model atomic.Pointer[embeddingModel]
	issue atomic.Pointer[string]
}

func loadEmbeddingModel(ctx context.Context, filename string) (*embeddingModel, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxEmbeddingModelBytes {
		return nil, errors.New("Recall embedding model must be a regular file of at most 64 MiB")
	}
	reader := &io.LimitedReader{R: file, N: maxEmbeddingModelBytes + 1}
	digest := sha256.New()
	scanner := bufio.NewScanner(io.TeeReader(reader, digest))
	model := &embeddingModel{words: make(map[string][]float32)}
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		fields := strings.Fields(scanner.Text())
		if len(fields) == 0 {
			continue
		}
		if model.dimensions == 0 && len(fields) == 2 {
			count, countErr := strconv.Atoi(fields[0])
			dimensions, dimensionErr := strconv.Atoi(fields[1])
			if countErr == nil && dimensionErr == nil && count > 0 {
				model.dimensions = dimensions
				continue
			}
		}
		if model.dimensions == 0 {
			model.dimensions = len(fields) - 1
		}
		if model.dimensions < 2 || model.dimensions > maxEmbeddingDimensions || len(fields) != model.dimensions+1 {
			return nil, errors.New("Recall embedding vectors have invalid or inconsistent dimensions")
		}
		if len(model.words) >= maxEmbeddingWords {
			return nil, errors.New("Recall embedding model exceeds 250000 words")
		}
		vector := make([]float32, model.dimensions)
		for index, field := range fields[1:] {
			value, err := strconv.ParseFloat(field, 32)
			if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
				return nil, errors.New("Recall embedding model contains an invalid vector value")
			}
			vector[index] = float32(value)
		}
		model.words[strings.ToLower(fields[0])] = vector
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(model.words) == 0 || reader.N == 0 {
		return nil, errors.New("Recall embedding model is empty or exceeds 64 MiB")
	}
	model.id = hex.EncodeToString(digest.Sum(nil))
	return model, nil
}

func (m *embeddingModel) encode(text string) []float64 {
	vector := make([]float64, m.dimensions)
	for _, word := range searchWord.FindAllString(strings.ToLower(text), 4096) {
		for i, value := range m.words[word] {
			vector[i] += float64(value)
		}
	}
	return normalizeEmbedding(vector)
}

func normalizeEmbedding(vector []float64) []float64 {
	var length float64
	for _, value := range vector {
		length += value * value
	}
	if length == 0 || math.IsNaN(length) || math.IsInf(length, 0) {
		return nil
	}
	length = math.Sqrt(length)
	for i := range vector {
		vector[i] /= length
	}
	return vector
}

func (m *embeddingModel) encodeBatch(ctx context.Context, texts []string) ([][]float64, error) {
	if m.localAPI != nil {
		return m.localAPI.encode(ctx, texts)
	}
	vectors := make([][]float64, len(texts))
	for i, text := range texts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		vectors[i] = m.encode(text)
	}
	return vectors, nil
}

func (s *Store) scheduleEmbeddings(ctx context.Context, load func(context.Context) (*embeddingModel, error)) func() {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		model, err := load(ctx)
		if err != nil {
			message := err.Error()
			s.embedding.issue.Store(&message)
			return
		}
		s.embedding.model.Store(model)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			if err := s.indexEmbeddingBatch(ctx, model); err != nil && !errors.Is(err, ErrAuthorityFrozen) {
				message := err.Error()
				s.embedding.issue.Store(&message)
			} else {
				s.embedding.issue.Store(nil)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() { cancel(); <-done }
}

func (s *Store) pendingEmbeddingBatch(ctx context.Context, modelID string) ([]Entry, error) {
	if !s.mu.TryRLock() {
		return nil, nil
	}
	defer s.mu.RUnlock()
	rows, err := s.db.QueryContext(ctx, `SELECT e.id,e.revision,e.title FROM entries e
		LEFT JOIN entry_embeddings m ON m.id=e.id AND m.revision=e.revision AND m.model=?
		WHERE m.id IS NULL ORDER BY e.revision LIMIT ?`, modelID, embeddingBatchSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []Entry
	for rows.Next() {
		var entry Entry
		if err := rows.Scan(&entry.ID, &entry.Revision, &entry.Title); err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

func (s *Store) indexEmbeddingBatch(ctx context.Context, model *embeddingModel) error {
	entries, err := s.pendingEmbeddingBatch(ctx, model.id)
	if err != nil || len(entries) == 0 {
		return err
	}
	texts := make([]string, len(entries))
	for i, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		body, err := os.ReadFile(s.versionPath(entry))
		if err != nil {
			return err
		}
		texts[i] = entry.Title + " " + string(body)
	}
	batch, err := model.encodeBatch(ctx, texts)
	if err != nil {
		return err
	}
	vectors := make([][]byte, len(entries))
	for i, vector := range batch {
		for _, value := range vector {
			vectors[i] = binary.LittleEndian.AppendUint32(vectors[i], math.Float32bits(float32(value)))
		}
		if len(vectors[i]) == 0 {
			vectors[i] = []byte{0}
		}
	}
	if !s.mu.TryLock() {
		return nil
	}
	defer s.mu.Unlock()
	lockCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	unlock, err := filelock.Acquire(lockCtx, filepath.Join(s.root, "write.lock"))
	if errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	if err != nil {
		return err
	}
	defer unlock()
	if err := s.requireWritable(); err != nil {
		return err
	}
	if s.capacity.MaxStorageBytes > 0 {
		used, err := s.diskUsage(ctx)
		if err != nil {
			return err
		}
		if used.StorageBytes > s.capacity.MaxStorageBytes-recallIndexWriteReserve {
			return ErrStorageQuota
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, entry := range entries {
		if _, err := tx.ExecContext(ctx, `INSERT INTO entry_embeddings (id,revision,model,vector)
			SELECT id,revision,?,? FROM entries WHERE id=? AND revision=?
			ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,model=excluded.model,vector=excluded.vector`,
			model.id, vectors[i], entry.ID, entry.Revision); err != nil {
			return err
		}
	}
	return tx.Commit()
}
