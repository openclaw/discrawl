package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMultilingualSearchPreservesMetadataFilters(t *testing.T) {
	ctx := context.Background()
	s, err := openWithLexicalTokenizers(ctx, filepath.Join(t.TempDir(), "discrawl.db"), map[string]LexicalTokenizer{
		"ko": stubLexicalTokenizer{tokenize: func(text string) string { return text }},
	})
	require.NoError(t, err)
	defer func() { _ = s.Close() }()

	now := time.Now().UTC()
	require.NoError(t, s.UpsertMessage(ctx, MessageRecord{
		ID: "wanted", GuildID: "g1", ChannelID: "c1", ChannelName: "alpha",
		AuthorID: "u1", AuthorName: "alice", CreatedAt: now.Format(time.RFC3339Nano),
		Content: "needle", NormalizedContent: "needle", RawJSON: `{}`,
	}))
	require.NoError(t, s.UpsertMessage(ctx, MessageRecord{
		ID: "other", GuildID: "g2", ChannelID: "c2", ChannelName: "beta",
		AuthorID: "u2", AuthorName: "bob", CreatedAt: now.Add(time.Minute).Format(time.RFC3339Nano),
		Content: "needle", NormalizedContent: "needle", RawJSON: `{}`,
	}))

	results, err := s.SearchMessages(ctx, SearchOptions{
		Query: "needle", GuildIDs: []string{"g1"}, Channel: "alpha", Author: "alice",
	})
	require.NoError(t, err)
	require.Equal(t, []string{"wanted"}, searchResultIDs(results))

	results, err = s.SearchMessages(ctx, SearchOptions{
		Query: "needle", GuildIDs: []string{"g1"}, Channel: "missing",
	})
	require.NoError(t, err)
	require.Empty(t, results)
}

func TestMultilingualSearchReportsQueryTokenizerFailure(t *testing.T) {
	ctx := context.Background()
	s, err := openWithLexicalTokenizers(ctx, filepath.Join(t.TempDir(), "discrawl.db"), map[string]LexicalTokenizer{
		"ko": stubLexicalTokenizer{tokenize: func(text string) string { return text }},
	})
	require.NoError(t, err)
	defer func() { _ = s.Close() }()
	s.lexicalTokenizers["ko"] = failingLexicalTokenizer{err: errors.New("query tokenizer failed")}

	_, err = s.SearchMessages(ctx, SearchOptions{Query: "needle"})
	require.ErrorContains(t, err, "tokenize ko query")
}

func TestMultilingualSearchFallsBackWhenDefaultFTSIsMissing(t *testing.T) {
	ctx := context.Background()
	s, err := openWithLexicalTokenizers(ctx, filepath.Join(t.TempDir(), "discrawl.db"), map[string]LexicalTokenizer{
		"ko": stubLexicalTokenizer{tokenize: func(text string) string { return text }},
	})
	require.NoError(t, err)
	defer func() { _ = s.Close() }()
	require.NoError(t, s.UpsertMessage(ctx, MessageRecord{
		ID: "fallback", GuildID: "g1", ChannelID: "c1",
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Content:   "needle", NormalizedContent: "needle", RawJSON: `{}`,
	}))
	_, err = s.DB().ExecContext(ctx, `drop table message_fts`)
	require.NoError(t, err)

	results, err := s.SearchMessages(ctx, SearchOptions{Query: "needle", Limit: 10})
	require.NoError(t, err)
	require.Equal(t, []string{"fallback"}, searchResultIDs(results))
}

func TestMultilingualDeleteRejectsUnsafeColumn(t *testing.T) {
	ctx := context.Background()
	s, err := openWithLexicalTokenizers(ctx, filepath.Join(t.TempDir(), "discrawl.db"), nil)
	require.NoError(t, err)
	defer func() { _ = s.Close() }()
	tx, err := s.DB().BeginTx(ctx, nil)
	require.NoError(t, err)
	defer rollback(tx)

	err = s.deleteLexicalMessagesTx(ctx, tx, "message_id", "unsafe")
	require.ErrorContains(t, err, "unsupported lexical delete column")
}

func TestFuseLexicalSearchResultsUsesDefaultLimit(t *testing.T) {
	ranking := make([]SearchResult, 25)
	for i := range ranking {
		ranking[i].MessageID = fmt.Sprintf("message-%02d", i)
	}
	results := fuseLexicalSearchResults([][]SearchResult{ranking}, 0)
	require.Len(t, results, 20)
	require.Equal(t, "message-00", results[0].MessageID)
}

func TestSearchWindowAcrossIndexesAndFallback(t *testing.T) {
	ctx := t.Context()
	s, err := openWithLexicalTokenizers(ctx, filepath.Join(t.TempDir(), "discrawl.db"), map[string]LexicalTokenizer{
		"ko": stubLexicalTokenizer{tokenize: replaceLexicalTerms(map[string]string{"회의기록": "회의 기록"})},
	})
	require.NoError(t, err)
	defer func() { _ = s.Close() }()
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	for i, text := range []string{"needle", "needle 회의기록", "needle"} {
		require.NoError(t, s.UpsertMessage(ctx, MessageRecord{
			ID: fmt.Sprintf("m%d", i), GuildID: DirectMessageGuildID, ChannelID: "room",
			CreatedAt: start.Add(time.Duration(i) * time.Minute).Format(time.RFC3339),
			Content:   text, NormalizedContent: text, RawJSON: "{}",
		}))
	}
	search := func(opts SearchOptions, want ...string) {
		t.Helper()
		results, err := s.SearchMessages(ctx, opts)
		require.NoError(t, err)
		require.Equal(t, want, searchResultIDs(results))
	}
	opts := SearchOptions{Query: "needle", Since: start.Add(time.Minute), Before: start.Add(2 * time.Minute)}
	search(opts, "m1")
	opts.All = true
	search(opts, "m1")
	search(SearchOptions{Query: "기록", Last: 1}, "m1")
	search(SearchOptions{Query: "needle", Last: 2}, "m1", "m2")

	_, err = s.DB().ExecContext(ctx, "drop table message_fts")
	require.NoError(t, err)
	search(opts, "m1")
	opts.All = false
	search(opts, "m1")
}
