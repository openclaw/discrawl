package cli

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/openclaw/discrawl/internal/report"
	"github.com/openclaw/discrawl/internal/store"
)

func TestTextOutputShowsControlCharactersAsCodes(t *testing.T) {
	label := "na\ame\x1b[1m\nx\u009b\u2028 👋🏽"
	labelText := `na\u0007me\u001b[1m\u000ax\u009b\u2028 👋🏽`
	body := "one\ttwo\nthree\r\x7f שלום"
	bodyWant := "one\ttwo\nthree\\u000d\\u007f שלום"
	messages := []store.MessageRow{{ChannelName: label, ChannelMetadataPresent: true, AuthorName: label, Content: body}}
	tests := []struct {
		name  string
		plain bool
		value any
		want  []string
	}{
		{"messages", false, messages, []string{"/" + labelText + "] " + labelText, "\n" + bodyWant + "\n"}},
		{"plain messages", true, messages, []string{"\t" + bodyWant + "\n"}},
		{"channels", false, []store.ChannelRow{{Name: label}}, []string{labelText + "\n"}},
		{"trends", false, report.Trends{Rows: []report.TrendsRow{{ChannelName: label}}}, []string{labelText + "  unknown"}},
		{"map", false, map[string]any{"name": label}, []string{"name=" + labelText + "\n"}},
		{"formatted JSON", false, struct{ Name string }{"a\x7f\u009b"}, []string{`"Name": "a\u007f\u009b"`}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			require.NoError(t, (&runtime{stdout: &out, plain: tc.plain}).print(tc.value))
			for _, want := range tc.want {
				require.Contains(t, out.String(), want)
			}
		})
	}

	var out bytes.Buffer
	require.NoError(t, printRows(&out, []string{"con\ntent"}, [][]string{{"one\ntwo\a"}}))
	require.Equal(t, "con\\u000atent\none\ntwo\\u0007\n", out.String())

	out.Reset()
	require.NoError(t, (&runtime{stdout: &out, json: true}).print(messages))
	var decoded []store.MessageRow
	require.NoError(t, json.Unmarshal(out.Bytes(), &decoded))
	require.Equal(t, label, decoded[0].ChannelName)
	require.Equal(t, body, decoded[0].Content)
}

func TestMemberTableTrimsBioAtCharacterBoundary(t *testing.T) {
	require.Equal(t, "123456789012345678901234567890123456...", trimForTable("123456789012345678901234567890123456👋🏽 hello"))
}
