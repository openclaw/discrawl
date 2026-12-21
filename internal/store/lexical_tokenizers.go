package store

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
)

type OpenOptions struct {
	RebuildLexicalIndexes bool
	LexicalLanguages      []string
	LexicalKiwiCommand    string
	LexicalKiwiModel      string
	LexicalJaCommand      string
	LexicalZhCommand      string
}

func OpenWithOptions(ctx context.Context, path string, opts OpenOptions) (*Store, error) {
	tokenizers, err := newLexicalTokenizers(opts)
	if err != nil {
		return nil, err
	}
	return openLexicalStore(ctx, path, tokenizers, opts.RebuildLexicalIndexes)
}

func OpenReadOnlyWithOptions(ctx context.Context, path string, opts OpenOptions) (*Store, error) {
	tokenizers, err := newLexicalTokenizers(opts)
	if err != nil {
		return nil, err
	}
	return openReadOnlyWithLexicalTokenizers(ctx, path, tokenizers)
}

func newLexicalTokenizers(opts OpenOptions) (map[string]LexicalTokenizer, error) {
	if len(opts.LexicalLanguages) == 0 {
		return nil, nil
	}
	tokenizers := make(map[string]LexicalTokenizer, len(opts.LexicalLanguages))
	for _, language := range opts.LexicalLanguages {
		tokenizer, err := newLexicalTokenizer(opts, language)
		if err != nil {
			closeLexicalTokenizers(tokenizers)
			return nil, err
		}
		tokenizers[language] = tokenizer
	}
	return tokenizers, nil
}

func newLexicalTokenizer(opts OpenOptions, language string) (LexicalTokenizer, error) {
	var command, fallback, model string
	switch language {
	case "ko":
		command, fallback, model = opts.LexicalKiwiCommand, "discrawl-kiwi", opts.LexicalKiwiModel
	case "ja":
		command, fallback = opts.LexicalJaCommand, "discrawl-ja"
	case "zh":
		command, fallback = opts.LexicalZhCommand, "discrawl-zh"
	case "ar":
		return newArabicLexicalTokenizer(), nil
	default:
		return nil, fmt.Errorf("unsupported lexical language %q", language)
	}
	identity, err := helperIdentity(language, command, fallback, model)
	if err != nil {
		return nil, err
	}
	return newLazyLexicalTokenizer(identity, func() (LexicalTokenizer, error) {
		cmd, err := newHelperLexicalCommand(command, fallback, model)
		if err != nil {
			return nil, fmt.Errorf("start %s lexical tokenizer: %w", language, err)
		}
		tokenizer, err := startHelperLexicalTokenizerCommand(language, cmd)
		if err != nil {
			return nil, fmt.Errorf("start %s lexical tokenizer: %w", language, err)
		}
		return tokenizer, nil
	}), nil
}

func helperIdentity(language, command, fallback, model string) (string, error) {
	command, err := expandLexicalPath(command, fallback)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(command) {
		if command != fallback {
			return "", fmt.Errorf("unsupported %s helper %q; use an absolute path or %s", fallback, command, fallback)
		}
		// Missing helpers remain lazy so metadata-only opens still work.
		if resolved, err := exec.LookPath(command); err == nil {
			command = resolved
		}
	}
	model, err = expandLexicalPath(model, "")
	if err != nil {
		return "", err
	}
	if model != "" {
		model, err = filepath.Abs(model)
		if err != nil {
			return "", err
		}
	}
	return lexicalFingerprint(language, command, model), nil
}
