package recall

import (
	"cmp"
	"context"
	"encoding/binary"
	"math"
	"slices"
)

type searchRank struct {
	entry Entry
	score float64
}

func betterSearchRank(a, b searchRank) int {
	if order := cmp.Compare(b.score, a.score); order != 0 {
		return order
	}
	if order := cmp.Compare(b.entry.Revision, a.entry.Revision); order != 0 {
		return order
	}
	return cmp.Compare(a.entry.ID, b.entry.ID)
}

func (s *Store) hybridSearch(ctx context.Context, text, query string, args []any, lexical []Entry, limit int) ([]Entry, error) {
	model := s.embedding.model.Load()
	if model == nil {
		return lexical, nil
	}
	vector := model.encode(text)
	if len(vector) == 0 {
		return lexical, nil
	}
	semantic, err := s.semanticRanks(ctx, query, append(args, model.id), vector)
	if err != nil {
		return lexical, ctx.Err()
	}
	if len(semantic) == 0 {
		return lexical, nil
	}
	limit = min(maxSearchResults, max(0, limit))
	slices.SortFunc(semantic, betterSearchRank)
	const rankOffset = 20
	combined := make(map[string]searchRank, len(lexical))
	for rank, entry := range lexical {
		combined[entry.ID] = searchRank{entry: entry, score: 1.0 / float64(rank+rankOffset)}
	}
	for rank, candidate := range semantic[:min(limit, len(semantic))] {
		item, found := combined[candidate.entry.ID]
		if !found {
			item.entry = candidate.entry
		}
		item.score += 0.8 * candidate.score / float64(rank+rankOffset)
		combined[item.entry.ID] = item
	}
	ranks := make([]searchRank, 0, len(combined))
	for _, item := range combined {
		ranks = append(ranks, item)
	}
	slices.SortFunc(ranks, betterSearchRank)
	var result []Entry
	for _, item := range ranks[:min(limit, len(ranks))] {
		result = append(result, item.entry)
	}
	return result, nil
}

func (s *Store) semanticRanks(ctx context.Context, query string, args []any, vector []float64) ([]searchRank, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ranks []searchRank
	for rows.Next() {
		var encoded []byte
		entry, err := s.scanSearchEntry(rows, false, &encoded)
		if err != nil {
			return nil, err
		}
		if len(encoded) != 4*len(vector) {
			continue
		}
		var similarity float64
		for i, value := range vector {
			similarity += value * float64(math.Float32frombits(binary.LittleEndian.Uint32(encoded[i*4:])))
		}
		if similarity >= 0.25 && !math.IsInf(similarity, 0) {
			ranks = append(ranks, searchRank{entry: entry, score: similarity})
		}
	}
	return ranks, rows.Err()
}
