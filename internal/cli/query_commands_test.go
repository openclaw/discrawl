package cli

import (
	"flag"
	"reflect"
	"testing"
)

func TestPermuteSearchFlags(t *testing.T) {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	for _, name := range []string{"channel", "mode", "guilds"} {
		fs.String(name, "", "")
	}
	fs.Bool("include-empty", false, "")
	got := permuteQueryFlags(fs, []string{
		"worker",
		"--channel", "c1",
		"--include-empty",
		"--mode=fts",
		"--guilds=g1",
		"--",
		"tail",
	})
	want := []string{"--channel", "c1", "--include-empty", "--mode=fts", "--guilds=g1", "worker", "tail"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("permuted = %#v", got)
	}
}
