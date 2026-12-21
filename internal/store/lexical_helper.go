package store

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type helperLexicalResponse struct {
	Groups [][]string `json:"groups"`
	Ready  bool       `json:"ready,omitempty"`
	Tokens string     `json:"tokens,omitempty"`
	Error  string     `json:"error,omitempty"`
}

func (t *externalLexicalTokenizer) QueryGroups(ctx context.Context, text string) ([][]string, error) {
	response, err := t.request(ctx, text, true)
	if err == nil && response.Groups == nil {
		return nil, fmt.Errorf("%s helper lacks query groups; rebuild the helper from the current Discrawl source", t.language)
	}
	return response.Groups, err
}

func (t *externalLexicalTokenizer) Tokenize(ctx context.Context, text string) (string, error) {
	response, err := t.request(ctx, text, false)
	return response.Tokens, err
}

type lockedBuffer struct {
	mutex  sync.Mutex
	buffer bytes.Buffer
}

func (b *lockedBuffer) Write(data []byte) (int, error) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	return b.buffer.Write(data)
}

func (b *lockedBuffer) String() string {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	return b.buffer.String()
}

func startHelperLexicalTokenizerCommand(language string, cmd *exec.Cmd) (LexicalTokenizer, error) {
	tokenizer := &externalLexicalTokenizer{
		language: language,
		command:  cmd,
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	cmd.Stderr = &tokenizer.stderr
	tokenizer.stdin = stdin
	tokenizer.stdout = bufio.NewScanner(stdout)
	tokenizer.stdout.Buffer(make([]byte, 4096), 8*1024*1024)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s lexical tokenizer: %w", language, err)
	}
	response, err := tokenizer.exchange(context.Background(), nil)
	if err != nil {
		_ = tokenizer.Close()
		return nil, fmt.Errorf("initialize %s lexical tokenizer: %w", language, err)
	}
	if !response.Ready {
		_ = tokenizer.Close()
		if response.Error == "" {
			return nil, fmt.Errorf("initialize %s lexical tokenizer", language)
		}
		return nil, errors.New(response.Error)
	}
	return tokenizer, nil
}

func newHelperLexicalCommand(command, defaultName, model string) (*exec.Cmd, error) {
	model, err := expandLexicalPath(model, "")
	if err != nil {
		return nil, fmt.Errorf("resolve Kiwi model: %w", err)
	}
	command, err = expandLexicalPath(command, defaultName)
	if err != nil {
		return nil, fmt.Errorf("resolve %s helper: %w", defaultName, err)
	}
	if !filepath.IsAbs(command) {
		if command != defaultName {
			return nil, fmt.Errorf(
				"unsupported %s helper %q; use an absolute path or %s",
				defaultName,
				command,
				defaultName,
			)
		}
		command, err = exec.LookPath(command)
		if err != nil {
			return nil, fmt.Errorf("find %s helper: %w", defaultName, err)
		}
	}
	args := []string{command}
	if model != "" {
		args = append(args, "--model", model)
	}
	return &exec.Cmd{
		Path: command,
		Args: args,
		Env:  lexicalWorkerEnvironment(os.Environ()),
	}, nil
}

func expandLexicalPath(path, fallback string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return fallback, nil
	}
	if !strings.HasPrefix(path, "~/") {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, strings.TrimPrefix(path, "~/")), nil
}

type externalLexicalTokenizer struct {
	language string
	command  *exec.Cmd
	stdin    io.WriteCloser
	stdout   *bufio.Scanner
	stderr   lockedBuffer
	mutex    sync.Mutex
}

func (t *externalLexicalTokenizer) Identity() string {
	return lexicalFingerprint(t.command.Args...)
}

func (t *externalLexicalTokenizer) request(ctx context.Context, text string, query bool) (helperLexicalResponse, error) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	if err := ctx.Err(); err != nil {
		return helperLexicalResponse{}, err
	}
	request, err := json.Marshal(struct {
		Text  string `json:"text"`
		Query bool   `json:"query"`
	}{text, query})
	if err != nil {
		return helperLexicalResponse{}, err
	}
	response, err := t.exchange(ctx, append(request, '\n'))
	if err != nil {
		return helperLexicalResponse{}, err
	}
	if response.Error != "" {
		return helperLexicalResponse{}, errors.New(response.Error)
	}
	return response, nil
}

// The startup handshake has no request. Once a request is sent, cancellation
// must stop the process so a late reply cannot satisfy the next request.
func (t *externalLexicalTokenizer) exchange(ctx context.Context, request []byte) (helperLexicalResponse, error) {
	type result struct {
		response helperLexicalResponse
		err      error
	}
	done := make(chan result, 1)
	go func() {
		if request != nil {
			if _, err := t.stdin.Write(request); err != nil {
				done <- result{err: fmt.Errorf("write %s tokenizer request: %w", t.language, err)}
				return
			}
		}
		response, err := t.readResponse()
		done <- result{response, err}
	}()
	var err error
	select {
	case output := <-done:
		return output.response, output.err
	case <-ctx.Done():
		err = ctx.Err()
	case <-time.After(30 * time.Second):
		if request == nil {
			err = errors.New("lexical tokenizer startup timed out after 30s")
		} else {
			err = errors.New("lexical tokenizer response timed out after 30s")
		}
	}
	_ = t.command.Process.Kill()
	<-done
	return helperLexicalResponse{}, err
}

func (t *externalLexicalTokenizer) readResponse() (helperLexicalResponse, error) {
	if !t.stdout.Scan() {
		if err := t.stdout.Err(); err != nil {
			return helperLexicalResponse{}, err
		}
		if detail := strings.TrimSpace(t.stderr.String()); detail != "" {
			return helperLexicalResponse{}, errors.New(detail)
		}
		return helperLexicalResponse{}, io.EOF
	}
	var response helperLexicalResponse
	if err := json.Unmarshal(t.stdout.Bytes(), &response); err != nil {
		return helperLexicalResponse{}, fmt.Errorf("decode lexical tokenizer response: %w", err)
	}
	return response, nil
}

func (t *externalLexicalTokenizer) Close() error {
	if t == nil || t.command == nil || t.command.Process == nil {
		return nil
	}
	t.mutex.Lock()
	defer t.mutex.Unlock()
	_ = t.stdin.Close()
	done := make(chan error, 1)
	go func() { done <- t.command.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-time.After(5 * time.Second):
		_ = t.command.Process.Kill()
		err = <-done
	}
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}

func lexicalWorkerEnvironment(parent []string) []string {
	allowed := map[string]struct{}{
		"HOME":       {},
		"LANG":       {},
		"LC_ALL":     {},
		"PATH":       {},
		"PATHEXT":    {},
		"SYSTEMROOT": {},
		"TEMP":       {},
		"TMP":        {},
		"TMPDIR":     {},
		"WINDIR":     {},
	}
	environment := make([]string, 0, len(allowed))
	for _, entry := range parent {
		key, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if _, ok := allowed[strings.ToUpper(key)]; ok {
			environment = append(environment, entry)
		}
	}
	return environment
}
