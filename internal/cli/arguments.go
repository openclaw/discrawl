package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/alecthomas/kong"
	"github.com/openclaw/discrawl/internal/headlinemetrics"
)

// Commands register flags before doing any work. Inspect the same declarations
// with zero defaults before dispatch loads configuration or opens services.
var commandParsers = map[string]func(*runtime, []string) error{
	"acquire":           (*runtime).runAcquire,
	"analytics quiet":   (*runtime).runAnalyticsQuiet,
	"analytics trends":  (*runtime).runAnalyticsTrends,
	"attachments":       (*runtime).runAttachments,
	"attachments fetch": (*runtime).runAttachmentsFetch,
	"channels resolve":  (*runtime).runChannelsResolve,
	"check-update":      (*runtime).runCheckUpdate,
	"cloud publish":     (*runtime).runCloudPublish,
	"coverage":          (*runtime).runCoverage,
	"delivery":          (*runtime).runDelivery,
	"diagnostics":       (*runtime).runDiagnostics,
	"digest":            (*runtime).runDigest,
	"dms":               (*runtime).runDirectMessages,
	"doctor":            (*runtime).runDoctor,
	"embed":             (*runtime).runEmbed,
	"failures":          (*runtime).runFailures,
	"init":              (*runtime).runInit,
	"maintenance":       (*runtime).runMaintenance,
	"members show":      (*runtime).runMembersShow,
	"mentions":          (*runtime).runMentions,
	"messages":          (*runtime).runMessages,
	"metadata":          (*runtime).runMetadata,
	"publish":           (*runtime).runPublish,
	"remote login":      (*runtime).runRemoteLogin,
	"report":            (*runtime).runReport,
	"search":            (*runtime).runSearch,
	"sql":               (*runtime).runSQL,
	"status":            (*runtime).runStatus,
	"subscribe":         (*runtime).runSubscribe,
	"subscribe-cloud":   (*runtime).runSubscribeCloud,
	"sync":              (*runtime).runSync,
	"tail":              (*runtime).runTail,
	"tui":               (*runtime).runTUI,
	"update":            (*runtime).runUpdate,
	"wiretap":           (*runtime).runWiretap,
}

func (r *runtime) parseFlags(fs *flag.FlagSet, args []string) error {
	if r.inspectFlags != nil {
		r.inspectFlags(fs)
		return flag.ErrHelp
	}
	return parseCommandFlags(fs, args)
}

func commandFlags(topic string) *flag.FlagSet {
	if topic == "maintenance" || topic == "delivery" {
		return nil
	}
	parent, sub, nested := strings.Cut(topic, " ")
	var args []string
	if nested {
		switch parent {
		case "metrics":
			fs, _ := headlinemetrics.CommandFlags(sub)
			return fs
		case "maintenance", "delivery":
			topic, args = parent, []string{sub}
		}
	}
	var flags *flag.FlagSet
	if parse := commandParsers[topic]; parse != nil {
		r := &runtime{stdout: io.Discard, stderr: io.Discard, inspectFlags: func(fs *flag.FlagSet) { flags = fs }}
		_ = parse(r, append(args, "--help"))
	}
	return flags
}

func rootFlags(parser *kong.Kong) *flag.FlagSet {
	fs := flag.NewFlagSet("discrawl", flag.ContinueOnError)
	for _, f := range parser.Model.Flags {
		if f.IsBool() {
			fs.Bool(f.Name, false, "")
		} else {
			fs.String(f.Name, "", "")
		}
	}
	return fs
}

func commandTopic(args []string) (string, []string) {
	if len(args) > 1 {
		sub := args[1]
		if args[0] == "analytics" {
			sub = strings.TrimSpace(sub)
		}
		topic := args[0] + " " + sub
		if _, ok := commandUsage[topic]; ok || topic == "attachments fetch" {
			return topic, args[2:]
		}
	}
	return canonicalHelpTopic(args[0]), args[1:]
}

// Go stops parsing flags at the first positional. Consume a later delimiter
// exactly once when joining the words of a member query.
func positionalArgs(args []string) []string {
	if i := slices.Index(args, "--"); i >= 0 {
		return append(args[:i:i], args[i+1:]...)
	}
	return args
}

func parsedPositionals(fs *flag.FlagSet, args []string) []string {
	if n := len(args) - fs.NArg(); n > 0 && args[n-1] == "--" {
		return fs.Args()
	}
	return positionalArgs(fs.Args())
}

func helpTopic(args []string, root *flag.FlagSet, globals []*kong.Flag) ([]string, bool) {
	if !slices.Contains(args, "-h") && !slices.Contains(args, "--help") {
		return nil, false
	}
	var words []string
	fs := root
	requested := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if arg == "-h" || arg == "--help" {
			requested = true
			continue
		}
		if name, prefixed := strings.CutPrefix(arg, "-"); prefixed {
			if fs != nil && i+1 < len(args) {
				// A separate "--" consumed by a value flag is not a delimiter.
				f := fs.Lookup(strings.TrimPrefix(name, "-"))
				if f != nil && !isSwitch(f) && !looksLikeFlag(args[i+1], fs, globals) {
					i++
				}
			}
			continue
		}
		if len(words) == 2 || len(words) == 0 && (arg == "help" || strings.TrimSpace(arg) == "") {
			continue
		}
		words = append(words, arg)
		topic, _ := commandTopic(words)
		fs = commandFlags(topic)
	}
	if !requested {
		return nil, false
	}
	if len(words) > 0 {
		topic, _ := commandTopic(words)
		if _, ok := commandUsage[canonicalHelpTopic(topic)]; ok {
			return strings.Fields(topic), true
		}
	}
	return nil, true
}

func isSwitch(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

func flagEnabled(fs *flag.FlagSet, name string) bool {
	return fs.Lookup(name).Value.String() == "true"
}

// Key by command path and flag name. No Discrawl option documents clearing
// a field by supplying an empty string.
var allowEmptyValue = map[string]bool{}

func privateArguments(topic string) bool {
	parent, _, _ := strings.Cut(topic, " ")
	return parent == "acquire" || parent == "delivery"
}

var longFlag = regexp.MustCompile(`^--[A-Za-z][A-Za-z0-9-]*(=.*)?$`)

func looksLikeFlag(arg string, fs *flag.FlagSet, globals []*kong.Flag) bool {
	if !strings.HasPrefix(arg, "-") {
		return false
	}
	key, _, _ := strings.Cut(arg, "=")
	if arg == "-h" || arg == "--help" || longFlag.MatchString(arg) {
		return true
	}
	if fs.Name() != "discrawl" && fs.Lookup(strings.TrimPrefix(strings.TrimPrefix(key, "-"), "-")) != nil {
		return true
	}
	for _, f := range globals {
		if key == "--"+f.Name || f.Short != 0 && key == "-"+string(f.Short) {
			return true
		}
		for _, alias := range f.Aliases {
			prefix := "--"
			if utf8.RuneCountInString(alias) == 1 {
				prefix = "-"
			}
			if key == prefix+alias {
				return true
			}
		}
	}
	return false
}

func positionalOnly(topic string) bool {
	return topic == "members search" || topic == "channels show"
}

func validateArgs(fs *flag.FlagSet, args []string, globals []*kong.Flag) error {
	literal := false
	positional := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !literal && arg == "--" {
			literal = true
			continue
		}
		if literal || positionalOnly(fs.Name()) || !strings.HasPrefix(arg, "-") || arg == "-" {
			if strings.TrimSpace(arg) == "" {
				return fmt.Errorf("%s needs a nonblank argument", fs.Name())
			}
			if fs.Name() == "discrawl" {
				break
			}
			positional = true
			continue
		}
		key, value, assigned := strings.Cut(arg, "=")
		name := strings.TrimPrefix(strings.TrimPrefix(key, "-"), "-")
		f := fs.Lookup(name)
		if f == nil {
			if fs.Name() == "discrawl" || positional && (fs.Name() == "sql" || fs.Name() == "members show") {
				// Kong owns global aliases. Go's flag parser leaves the
				// rest of a positional query (e.g. SELECT -1) alone.
				continue
			}
			if privateArguments(fs.Name()) {
				return fmt.Errorf("invalid %s options", fs.Name())
			}
			return fmt.Errorf("unknown option %s, put dash-prefixed arguments after --", key)
		}
		if positional && fs.Name() != "search" && fs.Name() != "channels resolve" {
			return fmt.Errorf("put %s before positional arguments or use -- for literal arguments", key)
		}
		if !assigned {
			if isSwitch(f) {
				continue
			}
			i++
			if i == len(args) || looksLikeFlag(args[i], fs, globals) {
				return fmt.Errorf("%s needs a value. Use --%s=VALUE for a literal flag name", key, name)
			}
			value = args[i]
		}
		if strings.TrimSpace(value) == "" && !allowEmptyValue[fs.Name()+" "+name] {
			return fmt.Errorf("%s needs a value. Supply --%s=VALUE or omit the flag if optional", key, name)
		}
		switch name {
		case "guild", "guilds", "channels", "include-channels", "exclude-channels":
			if len(csvList(value)) == 0 {
				return fmt.Errorf("%s needs at least one ID, omit it to use the default", key)
			}
		}
	}
	return nil
}

func parseCommand(rest []string, globals ...*kong.Flag) (*flag.FlagSet, error) {
	if _, ok := commandUsage[canonicalHelpTopic(rest[0])]; !ok {
		return nil, fmt.Errorf("unknown command %q", rest[0])
	}
	topic, args := commandTopic(rest)
	fs := commandFlags(topic)
	if fs == nil {
		fs = flag.NewFlagSet(topic, flag.ContinueOnError)
	}
	if err := validateArgs(fs, args, globals); err != nil {
		return nil, err
	}
	return fs, parseCommandFlags(fs, args)
}

func parseCommandFlags(fs *flag.FlagSet, args []string) error {
	topic := fs.Name()
	if positionalOnly(topic) {
		return validateTargetCount(fs, len(positionalArgs(args)))
	}
	if topic == "search" || topic == "channels resolve" {
		args = permuteQueryFlags(fs, args)
	}
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		// Acquisition and delivery errors must not echo private arguments.
		if privateArguments(topic) {
			return fmt.Errorf("invalid %s options", topic)
		}
		return err
	}
	// SQL arguments are joined with spaces. A line comment in a write
	// can swallow later arguments, including the WHERE condition.
	if topic == "sql" && fs.NArg() > 1 {
		for i, word := range fs.Args() {
			lateDash := i > 0 && strings.HasPrefix(strings.TrimSpace(word), "-")
			writePrefix := i < fs.NArg()-1 && flagEnabled(fs, "unsafe")
			if (lateDash || writePrefix) && strings.Contains(word, "--") {
				return errors.New("put -- before the first SQL word or quote the complete statement")
			}
		}
	}
	return validateTargetCount(fs, fs.NArg())
}

func validateTargetCount(fs *flag.FlagSet, count int) error {
	topic := fs.Name()
	switch topic {
	case "sync":
		if flagEnabled(fs, "no-update") && fs.Lookup("update").Value.String() != string(shareUpdateNever) {
			return errors.New("use either --no-update or --update, not both")
		}
	case "members", "channels":
		if count == 0 {
			return fmt.Errorf("%s requires a subcommand", topic)
		}
		return fmt.Errorf("unknown %s subcommand %q", topic, fs.Arg(0))
	case "sql":
		if flagEnabled(fs, "unsafe") != flagEnabled(fs, "confirm") {
			if flagEnabled(fs, "unsafe") {
				return errors.New("--unsafe requires --confirm")
			}
			return errors.New("--confirm requires --unsafe")
		}
		if fs.Arg(0) == "-" && count > 1 {
			return errors.New("sql reads from stdin with - alone, omit trailing arguments")
		}
		return nil
	case "version", "analytics", "remote", "cloud", "delivery", "maintenance", "metrics":
		return nil
	case "lexical":
		return errors.New("usage: discrawl lexical rebuild")
	case "metrics collect", "metrics import", "metrics status":
		if !flagPassed(fs, "config") {
			return fmt.Errorf("%s requires --config METRICS_CONFIG", topic)
		}
	case "members search", "search":
		if count == 0 || topic == "search" && count != 1 {
			return fmt.Errorf("%s requires a query", topic)
		}
		return nil
	case "members show":
		if count == 0 {
			return errors.New("members show requires a user id or query")
		}
		return nil
	case "channels show":
		if count != 1 {
			return errors.New("channels show requires a channel id")
		}
		return nil
	case "channels resolve":
		if count != 1 {
			return errors.New("channels resolve requires one channel id or name")
		}
		return nil
	case "subscribe":
		if count != 1 {
			return errors.New("subscribe requires one remote")
		}
		return nil
	case "subscribe-cloud", "remote login":
		if count > 1 {
			return fmt.Errorf("%s accepts at most one endpoint", topic)
		}
		if count == 1 && flagPassed(fs, "endpoint") {
			return errors.New("use either --endpoint or a positional endpoint")
		}
		if topic == "subscribe-cloud" {
			if count == 0 && !flagPassed(fs, "endpoint") {
				return errors.New("subscribe-cloud requires --endpoint")
			}
			if !flagPassed(fs, "archive") {
				return errors.New("subscribe-cloud requires --archive")
			}
		}
		return nil
	}
	if count != 0 {
		switch topic {
		case "status", "diagnostics", "doctor", "remote archives", "remote status", "whoami", "remote whoami":
			return fmt.Errorf("%s takes no arguments", topic)
		case "publish", "update", "report", "embed", "digest", "analytics quiet", "analytics trends":
			return fmt.Errorf("%s takes no positional arguments", topic)
		default:
			return fmt.Errorf("%s takes flags only", topic)
		}
	}
	return nil
}
