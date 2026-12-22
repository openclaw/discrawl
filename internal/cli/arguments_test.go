package cli

import (
	"bytes"
	"flag"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/alecthomas/kong"
	"github.com/stretchr/testify/require"
)

func TestRegisteredArguments(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	path := filepath.Join(dir, "broken.toml")
	require.NoError(t, os.WriteFile(path, []byte("["), 0o600))

	root, err := kong.New(&discrawlRootArgs{}, kong.NoDefaultHelp())
	require.NoError(t, err)
	var globalNames []string
	for _, f := range root.Model.Flags {
		globalNames = append(globalNames, "--"+f.Name)
		if f.Short != 0 {
			globalNames = append(globalNames, "-"+string(f.Short))
		}
		for _, alias := range f.Aliases {
			if utf8.RuneCountInString(alias) == 1 {
				globalNames = append(globalNames, "-"+alias)
			} else {
				globalNames = append(globalNames, "--"+alias)
			}
		}
	}
	var topics []string
	for _, spec := range discrawlCommandSpecs {
		topics = append(topics, spec.name)
	}
	for topic := range commandUsage {
		if strings.Contains(topic, " ") {
			topics = append(topics, topic)
		}
	}
	topics = append(topics, "attachments fetch", "")
	slices.Sort(topics)
	commands, options, values, cases := 0, 0, 0, 0
	for _, topic := range topics {
		prefix := strings.Fields(topic)
		fs := rootFlags(root)
		if topic != "" {
			canonical, _ := commandTopic(prefix)
			prefix = append([]string{"--config", path}, prefix...)
			fs = commandFlags(canonical)
			if fs == nil {
				if canonical != "delivery" && canonical != "maintenance" {
					require.NotContains(t, commandParsers, canonical, "no flags registered for %q", topic)
				}
				continue
			}
			require.Equal(t, canonical, fs.Name())
		}
		commands++
		names := slices.Clone(globalNames)
		if topic != "" {
			fs.VisitAll(func(f *flag.Flag) { names = append(names, "-"+f.Name, "--"+f.Name) })
		}
		slices.Sort(names)
		names = slices.Compact(names)
		var usage bytes.Buffer
		require.NoError(t, Run(t.Context(), append([]string{"help"}, strings.Fields(topic)...), &usage, io.Discard))
		require.Contains(t, usage.String(), "Usage")
		fs.VisitAll(func(f *flag.Flag) {
			options++
			key := "--" + f.Name
			invalid := [][]string{{key + "="}, {key + "= \t"}}
			if !isSwitch(f) {
				values++
				// Check token boundaries before numeric, time or enum decoding.
				for _, value := range []string{"-1.5", "-1001234567", "- first item", "-foo bar", "-5d", "- one\n- two", "-name", "-h=alice"} {
					require.NoError(t, validateArgs(fs, []string{key, value}, root.Model.Flags), "%s %s %q", topic, key, value)
					cases++
				}
				require.ErrorContains(t, validateArgs(fs, []string{key, "-h"}, root.Model.Flags), key+" needs a value")
				cases++
				for _, value := range append(slices.Clone(names), "--unknown-flag", "--jsn", "--help") {
					for _, suffix := range []string{value, value + "=test"} {
						err := validateArgs(fs, []string{key, suffix}, root.Model.Flags)
						require.ErrorContains(t, err, key+" needs a value", "%s %s %q", topic, key, suffix)
						require.NoError(t, validateArgs(fs, []string{key + "=" + suffix}, root.Model.Flags), "%s %s=%q", topic, key, suffix)
						cases += 2
					}
				}
				invalid = append(invalid, []string{key}, []string{key, ""}, []string{key, " \u2003"}, []string{key, "--json"})
				if topic != "" {
					invalid = append(invalid, []string{"-" + f.Name + "="}, []string{"-" + f.Name, " "})
				}
			}
			for _, suffix := range invalid {
				args := append(slices.Clone(prefix), suffix...)
				var out bytes.Buffer
				err := Run(t.Context(), args, &out, io.Discard)
				require.Equal(t, 2, ExitCode(err), "%q: %v", args, err)
				name, _, _ := strings.Cut(suffix[0], "=")
				require.ErrorContains(t, err, name, "%q", args)
				require.Empty(t, out.String(), "%q", args)
				cases++
			}
			for _, help := range []string{"-h", "--help"} {
				args := append(slices.Clone(prefix), key, help)
				var out, stderr bytes.Buffer
				require.NoError(t, Run(t.Context(), args, &out, &stderr), "%q", args)
				require.Equal(t, usage.String(), out.String(), "%q", args)
				require.Empty(t, stderr.String(), "%q", args)
				cases++
			}
		})
	}
	t.Logf("%d flag sets, %d options (%d value options), %d cases", commands, options, values, cases)
}

func TestArgumentDelimiterInSQL(t *testing.T) {
	_, path := writeSeededTestConfig(t)
	var out bytes.Buffer
	require.NoError(t, Run(t.Context(), []string{"--config", path, "sql", "--", "SELECT", "-1 AS result"}, &out, io.Discard))
	require.Contains(t, out.String(), "-1")
	fs, err := parseCommand([]string{"sql", "--", "--", "comment"})
	require.NoError(t, err)
	require.Equal(t, []string{"--", "comment"}, fs.Args())
	for _, args := range [][]string{
		{"sql", "SELECT", "--", "-1"},
		{"sql", "--unsafe", "--confirm", "DELETE FROM messages WHERE 0", "--", "OR 1"},
		{"sql", "--unsafe", "--confirm", "--", "DELETE FROM messages", "--", "WHERE 0"},
		{"sql", "--unsafe", "--confirm", "DELETE FROM messages", "--json", "WHERE 0"},
		{"sql", "--unsafe", "--confirm", "--", "DELETE FROM messages", " --comment", "WHERE 0"},
		{"sql", "--unsafe", "--confirm", "UPDATE messages SET pinned =", "-1 -- sentinel", "WHERE 0"},
		{"sql", "--unsafe", "--confirm", "UPDATE messages SET pinned =", "-1", "WHERE 1 -- comment", "AND 0"},
		{"sql", "--unsafe", "--confirm", "DELETE FROM messages -- comment", "WHERE 0"},
		{"sql", "SELECT 1", "--json", "WHERE 0"},
	} {
		err := Run(t.Context(), append([]string{"--config", path}, args...), io.Discard, io.Discard)
		require.Equal(t, 2, ExitCode(err))
		require.ErrorContains(t, err, "before the first SQL word")
	}
}

func TestArgumentErrorsKeepDeliveryInputPrivate(t *testing.T) {
	for _, args := range [][]string{
		{"delivery", "--fixture-private"},
		{"delivery", "unknown", "--fixture-private"},
		{"delivery", "cycle", "--timeout=fixture-private"},
		{"acquire", "--fixture-private"},
	} {
		var out bytes.Buffer
		err := Run(t.Context(), args, &out, &out)
		require.Equal(t, 2, ExitCode(err))
		require.NotContains(t, err.Error(), "fixture-private")
		require.Empty(t, out.String())
	}
}

func TestArgumentBoundaries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "broken.toml")
	require.NoError(t, os.WriteFile(path, []byte("["), 0o600))
	for _, name := range []string{"-1.5", "-1001234567", "- first item", "-q-not-an-alias", "-foo bar", "-5d", "- one\n- two"} {
		var out bytes.Buffer
		require.NoError(t, Run(t.Context(), []string{"--config", name, "version"}, &out, io.Discard))
		require.Equal(t, currentVersion()+"\n", out.String())
	}
	for _, args := range [][]string{
		{"members", "show"},
		{"members", "show", "--messages", "1", " "},
		{"members", "search", "--", ""},
		{"channels", "show", " "},
		{"channels", "resolve", "--", ""},
		{"search", ""},
		{"search", "--", " "},
		{"sql", " "},
		{"subscribe", ""},
		{"subscribe", "--force", "synthetic.git", "--no-import"},
		{"subscribe", "synthetic.git", "--branch", "backup"},
		{"sync", "--no-update", "--update=force", "--"},
		{"sync", "-update", "force", "-no-update"},
		{"sync", "--", "--update=force"},
		{"metrics", "status"},
		{"subscribe-cloud", " "},
		{"subscribe-cloud", "--archive", "sample"},
		{"subscribe-cloud", "--endpoint=example.invalid"},
		{"remote", "login", ""},
		{"help", "unknown"},
		{"help", "members", "unknown"},
		{"search", "query", "-channel", ""},
		{"publish", "--exclude-channels=, ,"},
		{"sync", "--channels", ","},
		{"messages", "--channel", "", "--channel", "c1"},
		{"messages", "--channel", "--dm"},
		{"attachments", "fetch", "--author", "-dm=false"},
		{"analytics", " trends ", "--channel="},
		{"analytics", " quiet ", "--since"},
		{"update", "--force", "-ref="},
		{"--config", " ", "status"},
		{"--config", "-q", "status"},
		{"--config", "--jsn", "status"},
		{"publish", "--include-channels", "--jsn"},
		{"publish", "--exclude-channels", "-v=false"},
		{"update", "--force", "--ref", "-no-fetch"},
	} {
		var out bytes.Buffer
		err := Run(t.Context(), append([]string{"--config", path}, args...), &out, io.Discard)
		require.Equal(t, 2, ExitCode(err), "%q: %v", args, err)
		require.Empty(t, out.String())
	}
	for _, args := range [][]string{
		{"--help", "members", "show"},
		{"members", "-h", "show"},
		{"--config", "--help", "members", "show"},
		{"--config=", "members", "show", "user", "--help"},
		{"help", "members", "show"},
		{"members", "show", "user", "--messages", "--help"},
		{"members", "show", "", "-h"},
	} {
		var out bytes.Buffer
		require.NoError(t, Run(t.Context(), args, &out, io.Discard), "%q", args)
		require.Equal(t, commandUsage["members show"], out.String(), "%q", args)
	}
	for _, args := range [][]string{
		{"search", "--author", "--", "--help"},
		{"search", "term", "-author", "--", "-h"},
		{"--config", "--", "search", "-h"},
		{"--config", "-config", "search", "--help"},
	} {
		var out bytes.Buffer
		require.NoError(t, Run(t.Context(), args, &out, io.Discard))
		require.Equal(t, commandUsage["search"], out.String())
	}
}
