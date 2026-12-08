package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/openclaw/crawlkit/embed"
	"io"
	"math"
	"unicode/utf8"

	"github.com/openclaw/discrawl/internal/store"
)

// history-batch is the local typed pipe used by the crawler-owned history
// producer. It accepts text on stdin so no archived text or credential is
// visible in a process listing. Access and source identity are bound by that
// producer before an output can become readable.
func (r *runtime) runHistoryEmbeddingBatch(in io.Reader) error {
	cfg := r.cfg.Search.Embeddings
	if !cfg.Enabled || cfg.Model != "text-embedding-3-large" || cfg.Provider != "openai" || cfg.Dimensions != 3072 || cfg.BaseURL != "https://clawrouter.openclaw.ai/v1/native/openai/v1" {
		return errors.New("history vector model configuration mismatch")
	}
	var texts []string
	dec := json.NewDecoder(io.LimitReader(in, 64<<20))
	if err := dec.Decode(&texts); err != nil {
		return errors.New("invalid history input batch")
	}
	if len(texts) == 0 || len(texts) > 256 {
		return errors.New("invalid history input count")
	}
	for _, text := range texts {
		if text == "" || !utf8.ValidString(text) || utf8.RuneCountInString(text) > cfg.MaxInputChars {
			return errors.New("invalid history input length")
		}
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("unexpected history batch suffix")
	}
	factory := r.newEmbed
	if factory == nil {
		factory = newEmbeddingProvider
	}
	p, err := factory(cfg)
	if err != nil {
		return errors.New("history provider configuration unavailable")
	}
	batch, err := p.Embed(r.ctx, texts)
	if err != nil {
		if httpErr, ok := errors.AsType[*embed.HTTPError](err); ok {
			return fmt.Errorf("history provider HTTP %d", httpErr.StatusCode)
		}
		return errors.New("history provider unavailable")
	}
	if batch.Model != cfg.Model || batch.Dimensions != cfg.Dimensions || len(batch.Vectors) != len(texts) {
		return errors.New("history provider output identity mismatch")
	}
	blobs := make([][]byte, len(texts))
	for i, v := range batch.Vectors {
		if len(v) != cfg.Dimensions {
			return errors.New("history provider vector shape mismatch")
		}
		nonzero := false
		for _, x := range v {
			if math.IsInf(float64(x), 0) || math.IsNaN(float64(x)) {
				return errors.New("nonfinite history vector")
			}
			nonzero = nonzero || x != 0
		}
		if !nonzero {
			return errors.New("empty history vector")
		}
		blobs[i], err = store.EncodeEmbeddingVector(v)
		if err != nil {
			return err
		}
	}
	return json.NewEncoder(r.stdout).Encode(struct {
		Model      string   `json:"model"`
		Dimensions int      `json:"dimensions"`
		Vectors    [][]byte `json:"vectors"`
	}{batch.Model, batch.Dimensions, blobs})
}
