package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/alecthomas/kong"
	"github.com/bwmarrin/discordgo"
	"github.com/openclaw/crawlkit/embed"
	"github.com/openclaw/discrawl/internal/config"
	"github.com/openclaw/discrawl/internal/discord"
	"github.com/openclaw/discrawl/internal/headlinemetrics"
	"github.com/openclaw/discrawl/internal/share"
	"github.com/openclaw/discrawl/internal/store"
	"github.com/openclaw/discrawl/internal/syncer"
)

type cliError struct {
	code int
	err  error
}

func (e *cliError) Error() string {
	return e.err.Error()
}

func (e *cliError) Unwrap() error {
	return e.err
}

func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	if errors.Is(err, context.Canceled) {
		return 1
	}
	if codeErr, ok := errors.AsType[*cliError](err); ok {
		return codeErr.code
	}
	return 1
}

func Run(ctx context.Context, args []string, stdout, stderr io.Writer) (runErr error) {
	var global discrawlRootArgs
	defer func() {
		runErr = store.NormalizeContextError(ctx, runErr)
		if runErr != nil && global.PublicErrors {
			runErr = &publicError{err: runErr}
		}
	}()
	parser, err := kong.New(&global, kong.Name("discrawl"), kong.NoDefaultHelp(),
		kong.WithHyphenPrefixedParameters(true), kong.Writers(stdout, stderr), kong.Exit(func(int) {}))
	if err != nil {
		return err
	}
	root := rootFlags(parser)
	if topic, ok := helpTopic(args, root, parser.Model.Flags); ok {
		if len(topic) == 0 {
			return printUsage(stdout)
		}
		return printCommandUsage(stdout, topic)
	}
	_, parseErr := parser.Parse(args)
	if parseErr != nil {
		// Kong traces flags before applying them. Preserve this opt-in on
		// parse failure without interpreting command arguments as root flags.
		if parsed, ok := errors.AsType[*kong.ParseError](parseErr); ok && parsed.Context != nil {
			for _, path := range parsed.Context.Path {
				if path.Flag != nil && path.Flag.Name == "public-errors" {
					if value := parsed.Context.Value(path); value.IsValid() {
						global.PublicErrors = value.Bool()
					}
				}
			}
		}
	}
	if err := validateArgs(root, args, parser.Model.Flags); err != nil {
		return usageErr(err)
	}
	if parseErr != nil {
		return usageErr(parseErr)
	}
	rest := global.Args
	if global.Version {
		if len(rest) > 0 && rest[0] != "help" {
			if _, err := parseCommand(rest, parser.Model.Flags...); err != nil {
				return usageErr(err)
			}
		}
		_, _ = io.WriteString(stdout, currentVersion()+"\n")
		return nil
	}
	if len(rest) == 0 || (rest[0] == "help" && len(rest) == 1) {
		return printUsage(stdout)
	}
	if rest[0] == "help" {
		return printCommandUsage(stdout, rest[1:])
	}
	if len(rest) == 2 && rest[1] == "help" {
		switch rest[0] {
		case "tui", "sql", "attachments", "metrics":
			return printCommandUsage(stdout, rest[:1])
		}
	}
	level := slog.LevelInfo
	if global.Quiet {
		level = slog.LevelError
	}
	if global.Verbose {
		level = slog.LevelDebug
	}
	runtime := &runtime{
		globals:    parser.Model.Flags,
		configPath: global.Config,
		ctx:        ctx,
		stdout:     stdout,
		stderr:     stderr,
		json:       global.JSON,
		plain:      global.Plain,
		logger:     slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: level})),
	}
	return runtime.dispatch(rest)
}

type discrawlGlobalArgs struct {
	PublicErrors bool   `name:"public-errors" help:"Emit a public-safe terminal error record; other output remains private."`
	Config       string `help:"Config path."`
	JSON         bool   `name:"json" help:"Write JSON output."`
	Plain        bool   `help:"Write stable plain text output when available."`
	Quiet        bool   `short:"q" help:"Only log errors."`
	Verbose      bool   `short:"v" help:"Enable debug logging."`
	Version      bool   `help:"Print version and exit."`
	NoColor      bool   `name:"no-color" help:"Disable color output."`
}

type discrawlRootArgs struct {
	discrawlGlobalArgs
	Args []string `arg:"" optional:"" passthrough:"partial" name:"command" help:"Command and arguments."`
}

type discrawlHelpArgs struct {
	discrawlGlobalArgs
}

type discrawlCommandSpec struct {
	name        string
	description string
}

var discrawlCommandSpecs = []discrawlCommandSpec{
	{name: "maintenance", description: "Preview or compact the change feed or prune repeat message checks."},
	{name: "metadata", description: "Print archive snapshot metadata."},
	{name: "check-update", description: "Check GitHub Releases for a newer Discrawl build."},
	{name: "version", description: "Print the Discrawl version."},
	{name: "init", description: "Initialize Discrawl configuration."},
	{name: "sync", description: "Sync Discord data into the local archive."},
	{name: "tail", description: "Continuously archive new Discord messages."},
	{name: "tap", description: "Import Discord Desktop cache data (wiretap alias)."},
	{name: "cache-import", description: "Import Discord Desktop cache data (wiretap alias)."},
	{name: "wiretap", description: "Import Discord Desktop cache data."},
	{name: "search", description: "Search archived messages."},
	{name: "lexical", description: "Rebuild optional language search indexes."},
	{name: "tui", description: "Explore the archive in an interactive terminal UI."},
	{name: "messages", description: "List archived messages."},
	{name: "digest", description: "Summarize recent archive activity."},
	{name: "analytics", description: "Analyze archive activity and trends."},
	{name: "metrics", description: "Collect public invite counts in a separate metrics database."},
	{name: "dms", description: "List local Discord Desktop conversations."},
	{name: "mentions", description: "List archived mentions."},
	{name: "attachments", description: "List or fetch archived attachments."},
	{name: "embed", description: "Generate embeddings for archived messages."},
	{name: "sql", description: "Run SQL queries against the local archive."},
	{name: "members", description: "Inspect archived Discord members."},
	{name: "channels", description: "Inspect and resolve archived channels."},
	{name: "status", description: "Show archive status and freshness."},
	{name: "diagnostics", description: "Report SQLite and sync-lock diagnostics."},
	{name: "coverage", description: "Report archive coverage."},
	{name: "failures", description: "List retained sync and import failures."},
	{name: "remote", description: "Access a configured remote archive."},
	{name: "acquire", description: "Collect message creation windows through the PostgreSQL API."},
	{name: "delivery", description: "Stage and deliver qualified native changes."},
	{name: "whoami", description: "Show the configured remote identity."},
	{name: "report", description: "Generate archive reports."},
	{name: "publish", description: "Publish the configured archive snapshot."},
	{name: "doctor", description: "Check Discrawl configuration and dependencies."},
	{name: "cloud", description: "Manage a Cloudflare-backed remote archive."},
	{name: "subscribe", description: "Configure a read-only snapshot subscription."},
	{name: "subscribe-cloud", description: "Configure a read-only cloud archive."},
	{name: "update", description: "Update the configured archive snapshot."},
}

func newDiscrawlHelpParser(stdout io.Writer) (*kong.Kong, error) {
	var root discrawlHelpArgs
	var command struct{}
	options := []kong.Option{
		kong.Name("discrawl"),
		kong.Description("discrawl archives Discord guild data into local SQLite."),
		kong.Writers(stdout, io.Discard),
		kong.Exit(func(int) {}),
		kong.ConfigureHelp(kong.HelpOptions{Compact: true, NoExpandSubcommands: true}),
	}
	for _, spec := range discrawlCommandSpecs {
		options = append(options, kong.DynamicCommand(spec.name, spec.description, "", &command))
	}
	return kong.New(&root, options...)
}

func printKongUsage(stdout io.Writer) error {
	parser, err := newDiscrawlHelpParser(stdout)
	if err != nil {
		return err
	}
	_, _ = parser.Parse([]string{"--help"})
	return nil
}

func canonicalHelpTopic(topic string) string {
	if topic == "tap" || topic == "cache-import" {
		return "wiretap"
	}
	if topic == "attachments fetch" {
		return "attachments"
	}
	return topic
}

type runtime struct {
	globals        []*kong.Flag
	inspectFlags   func(*flag.FlagSet)
	ctx            context.Context
	configPath     string
	cfg            config.Config
	stdout         io.Writer
	stderr         io.Writer
	json           bool
	plain          bool
	logger         *slog.Logger
	store          *store.Store
	client         discordClient
	syncer         syncService
	dbLockHeld     bool
	lockStarted    time.Time
	lockOperation  string
	lockToken      string
	lockTokenFree  func() error
	openStore      func(context.Context, string) (*store.Store, error)
	rebuildLexical bool
	newDiscord     func(config.Config) (discordClient, error)
	newRemote      func(config.Config) (remoteArchiveClient, error)
	newSyncer      func(syncer.Client, *store.Store, *slog.Logger) syncService
	newEmbed       func(config.EmbeddingsConfig) (embed.Provider, error)
	now            func() time.Time
}

func crawlkitEmbeddingConfig(cfg config.EmbeddingsConfig) embed.Config {
	return embed.Config{
		Provider:       cfg.Provider,
		Model:          cfg.Model,
		BaseURL:        cfg.BaseURL,
		APIKeyEnv:      cfg.APIKeyEnv,
		Dimensions:     cfg.Dimensions,
		RequestTimeout: cfg.RequestTimeout,
		MaxInputChars:  cfg.MaxInputChars,
	}
}

type discordClient interface {
	syncer.Client
	Close() error
	Self(context.Context) (*discordgo.User, error)
	Guilds(context.Context) ([]*discordgo.UserGuild, error)
}

type syncService interface {
	DiscoverGuilds(context.Context) ([]*discordgo.UserGuild, error)
	Sync(context.Context, syncer.SyncOptions) (syncer.SyncStats, error)
	RunTail(context.Context, []string, time.Duration) error
}

type tailReadyConfigurer interface {
	SetTailReadyCallback(func(context.Context) error)
}

type tailEmbeddingsConfigurer interface {
	SetTailEmbeddings(bool)
}

type tailStartupRepairConfigurer interface {
	SetTailRepairOnStart(bool)
}

type tailMessageFailureReplayer interface {
	ReplayTailMessageFailures(context.Context, []string, int) (syncer.TailMessageReplayStats, error)
}

type attachmentTextConfigurer interface {
	SetAttachmentTextEnabled(bool)
}

type channelExclusionConfigurer interface {
	SetChannelExclusions([]string, []string)
}

type categoryInclusionConfigurer interface {
	SetIncludedCategories([]string)
}

type repairOffsetConfigurer interface {
	SetRepairOffset(time.Duration)
}

func (r *runtime) dispatch(rest []string) error {
	fs, err := parseCommand(rest, r.globals...)
	if err != nil {
		return usageErr(err)
	}
	switch rest[0] {
	case "version":
		_, _ = io.WriteString(r.stdout, currentVersion()+"\n")
		return nil
	case "metrics":
		return headlinemetrics.Run(r.ctx, rest[1:], "discrawl", headlinemetrics.CollectDiscord, os.Stdin, r.stdout, r.stderr)
	case "maintenance", "acquire", "delivery":
		// These commands own their paths and never load the archive config.
		return commandParsers[rest[0]](r, rest[1:])
	}
	r.configPath = config.ResolvePath(r.configPath)
	r.maybeNotifyRelease(rest)
	if r.configuredForCloudReadOnly() {
		switch rest[0] {
		case "metadata", "check-update", "search", "messages", "status", "doctor", "subscribe-cloud", "remote", "whoami":
			// These commands use the API or manage configuration without opening
			// the archive. Legacy readers and writers must never fall back to SQLite.
		default:
			return usageErr(fmt.Errorf("%s is not available in cloud mode; use an API-backed command", rest[0]))
		}
	}
	run := func() error {
		return commandParsers[canonicalHelpTopic(rest[0])](r, rest[1:])
	}
	switch rest[0] {
	case "metadata", "check-update", "init", "search", "messages", "attachments", "subscribe", "subscribe-cloud", "doctor":
		return run()
	case "tail":
		operation := "tail-starting"
		if flagEnabled(fs, "replay-failures-only") {
			operation = "tail-failure-replay"
		}
		return r.withServicesLockedOperation(true, operation, run)
	case "sync", "wiretap", "tap", "cache-import", "diagnostics":
		return r.withConfig(run)
	case "lexical":
		if len(rest) != 2 || rest[1] != "rebuild" {
			return usageErr(errors.New("usage: discrawl lexical rebuild"))
		}
		r.rebuildLexical = true
		return r.withLocalStoreLocked(false, func() error {
			if r.json {
				return r.print(struct {
					Languages []string `json:"languages"`
				}{Languages: r.cfg.Search.Lexical.Languages})
			}
			_, err := fmt.Fprintln(r.stdout, "Lexical indexes rebuilt.")
			return err
		})
	case "tui", "coverage", "failures":
		return r.withLocalStoreReadOnly(run)
	case "digest", "mentions", "report":
		return r.withLocalStoreRead(true, run)
	case "analytics":
		return r.runAnalytics(rest[1:])
	case "dms":
		return r.withLocalStoreRead(false, run)
	case "embed":
		return r.withLocalStoreLocked(true, run)
	case "sql":
		if flagEnabled(fs, "unsafe") {
			return r.withLocalStoreLocked(true, run)
		}
		return r.withLocalStoreRead(true, run)
	case "members":
		return r.withLocalStoreRead(true, func() error { return r.runMembers(rest[1:]) })
	case "channels":
		return r.withLocalStoreRead(true, func() error { return r.runChannels(rest[1:]) })
	case "status":
		if r.configuredForCloudReadOnly() {
			return r.withConfig(run)
		}
		return r.withLocalStoreReadOnly(run)
	case "publish", "update":
		if rest[0] == "publish" && flagEnabled(fs, "check") {
			return r.withLocalStoreReadOnly(run)
		}
		return r.withServicesAutoLocked(false, false, true, run)
	case "cloud":
		return r.runCloud(rest[1:])
	case "remote":
		return r.runRemote(rest[1:])
	case "whoami":
		return r.withConfig(func() error { return r.runRemoteWhoami(rest[1:]) })
	default:
		return usageErr(fmt.Errorf("unknown command %q", rest[0]))
	}
}

func (r *runtime) configuredForCloudReadOnly() bool {
	cfg, err := config.Load(r.configPath)
	return err == nil && cfg.RemoteCloudReadOnly()
}

func (r *runtime) loadConfigOrDefault() (config.Config, error) {
	cfg, err := config.Load(r.configPath)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return config.Config{}, configErr(err)
		}
		cfg = config.Default()
		if err := cfg.Normalize(); err != nil {
			return config.Config{}, configErr(err)
		}
	}
	return cfg, nil
}

func (r *runtime) withConfig(fn func() error) error {
	cfg, err := r.loadConfigOrDefault()
	if err != nil {
		return err
	}
	r.cfg = cfg
	return fn()
}

func (r *runtime) withServicesLockedOperation(withDiscord bool, operation string, fn func() error) error {
	return r.withServicesUpdateLockedOperation(withDiscord, boolShareUpdateMode(!withDiscord), true, operation, fn)
}

func (r *runtime) withLocalStoreLocked(autoShareUpdate bool, fn func() error) error {
	return r.withConfig(func() error {
		return r.withLocalStoreUpdateLocked(boolShareUpdateMode(autoShareUpdate), fn)
	})
}

func (r *runtime) withLocalStoreRead(autoShareUpdate bool, fn func() error) error {
	return r.withLocalStoreReadUpdate(boolShareUpdateMode(autoShareUpdate), fn)
}

func (r *runtime) prepareLocalStore(cfg config.Config) (string, error) {
	if err := config.EnsureRuntimeDirs(cfg); err != nil {
		return "", configErr(err)
	}
	dbPath, err := config.ExpandPath(cfg.DBPath)
	if err != nil {
		return "", configErr(err)
	}
	r.cfg = cfg
	return dbPath, nil
}

func (r *runtime) withLocalStoreReadUpdate(updateMode shareUpdateMode, fn func() error) error {
	cfg, err := r.loadConfigOrDefault()
	if err != nil {
		return err
	}
	dbPath, err := r.prepareLocalStore(cfg)
	if err != nil {
		return err
	}
	if r.shouldAutoUpdateShare(updateMode) {
		if err := r.autoUpdateShareIfLockAvailable(dbPath, updateMode); err != nil {
			return err
		}
	}
	return r.openLocalStoreReadOnly(dbPath, func() error {
		if r.store == nil {
			return dbErr(errors.New("command requires a local SQLite archive"))
		}
		return fn()
	})
}

func (r *runtime) withLocalStoreUpdateLocked(updateMode shareUpdateMode, fn func() error) error {
	dbPath, err := r.prepareLocalStore(r.cfg)
	if err != nil {
		return err
	}
	return r.withSyncLock(func() error {
		return r.openServices(dbPath, false, updateMode, fn)
	})
}

func (r *runtime) shouldAutoUpdateShare(mode shareUpdateMode) bool {
	return os.Getenv("DISCRAWL_NO_AUTO_UPDATE") != "1" &&
		r.cfg.ShareEnabled() &&
		(mode == shareUpdateForce || mode == shareUpdateAuto || (mode == shareUpdateConfigured && r.cfg.Share.AutoUpdate))
}

func (r *runtime) autoUpdateShareIfLockAvailable(dbPath string, updateMode shareUpdateMode) error {
	locked, err := r.tryWithSyncLock(func() error {
		var openErr error
		r.store, openErr = r.openWritableStore(dbPath)
		if openErr != nil {
			return dbErr(openErr)
		}
		defer func() {
			_ = r.store.Close()
			r.store = nil
		}()
		return r.autoUpdateShare(updateMode)
	})
	if err != nil {
		return err
	}
	if !locked {
		r.logger.Info("share update skipped; sync lock is held")
	}
	return nil
}

func (r *runtime) withLocalStoreReadOnly(fn func() error) error {
	cfg, err := r.loadConfigOrDefault()
	if err != nil {
		return err
	}
	dbPath, err := config.ExpandPath(cfg.DBPath)
	if err != nil {
		return configErr(err)
	}
	r.cfg = cfg
	return r.openLocalStoreReadOnly(dbPath, fn)
}

func (r *runtime) openLocalStoreReadOnly(dbPath string, fn func() error) error {
	r.store = nil
	s, err := r.openConfiguredReadOnlyStore(dbPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fn()
		}
		return dbErr(err)
	}
	r.store = s
	defer func() {
		_ = r.store.Close()
		r.store = nil
	}()
	return fn()
}

func (r *runtime) openConfiguredReadOnlyStore(path string) (*store.Store, error) {
	if len(r.cfg.Search.Lexical.Languages) == 0 {
		return store.OpenReadOnly(r.ctx, path)
	}
	return store.OpenReadOnlyWithOptions(r.ctx, path, r.lexicalOptions())
}

func (r *runtime) withServicesAutoLocked(withDiscord, autoShareUpdate, lockDB bool, fn func() error) error {
	return r.withServicesUpdateLockedOperation(withDiscord, boolShareUpdateMode(autoShareUpdate), lockDB, "writer", fn)
}

func (r *runtime) withMessagesSyncServices(fn func() error) error {
	return r.withServicesUpdateLockedOperation(true, shareUpdateConfigured, true, "messages-sync", fn)
}

func (r *runtime) withServicesUpdateLockedOperation(withDiscord bool, updateMode shareUpdateMode, lockDB bool, operation string, fn func() error) error {
	cfg, err := config.Load(r.configPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return configErr(fmt.Errorf("config file not found at %s; run `discrawl init`, pass `--config <path>`, or set %s", r.configPath, config.DefaultConfigEnv))
		}
		return configErr(err)
	}
	dbPath, err := r.prepareLocalStore(cfg)
	if err != nil {
		return err
	}
	open := func() error { return r.openServices(dbPath, withDiscord, updateMode, fn) }
	if !lockDB {
		return open()
	}
	if operation == "messages-sync" {
		return r.withMessagesSyncLock(open)
	}
	return r.withSyncLockOperation(operation, open)
}

func (r *runtime) openServices(dbPath string, withDiscord bool, updateMode shareUpdateMode, fn func() error) error {
	var err error
	r.store, err = r.openWritableStore(dbPath)
	if err != nil {
		return dbErr(err)
	}
	defer func() { _ = r.store.Close() }()
	if updateMode != shareUpdateNever && os.Getenv("DISCRAWL_NO_AUTO_UPDATE") != "1" {
		if err := r.autoUpdateShare(updateMode); err != nil {
			return err
		}
	}
	if withDiscord {
		if err := r.ensureDiscordServices(); err != nil {
			return err
		}
		if r.client != nil {
			defer func() { _ = r.client.Close() }()
		}
	}
	return fn()
}

func (r *runtime) lexicalOptions() store.OpenOptions {
	lex := r.cfg.Search.Lexical
	return store.OpenOptions{
		LexicalLanguages:   lex.Languages,
		LexicalKiwiCommand: lex.KiwiCommand,
		LexicalKiwiModel:   lex.KiwiModel,
		LexicalJaCommand:   lex.JaCommand,
		LexicalZhCommand:   lex.ZhCommand,
	}
}

func (r *runtime) openWritableStore(path string) (*store.Store, error) {
	if r.openStore != nil {
		return r.openStore(r.ctx, path)
	}
	opts := r.lexicalOptions()
	opts.RebuildLexicalIndexes = r.rebuildLexical
	return store.OpenWithOptions(r.ctx, path, opts)
}

func (r *runtime) discordWithToken(cfg config.Config, token string) (discordClient, error) {
	if r.newDiscord != nil {
		return r.newDiscord(cfg)
	}
	return discord.New(token)
}

func (r *runtime) makeSyncer(client syncer.Client, s *store.Store) syncService {
	if r.newSyncer != nil {
		return r.newSyncer(client, s, r.logger)
	}
	return syncer.New(client, s, r.logger)
}

func (r *runtime) ensureDiscordServices() error {
	var token config.TokenResolution
	var err error
	if r.newDiscord == nil {
		token, err = config.ResolveDiscordToken(r.cfg)
		if err != nil {
			return authErr(err)
		}
	}
	client, err := r.discordWithToken(r.cfg, token.Token)
	if err != nil {
		return authErr(err)
	}
	r.client = client
	r.syncer = r.makeSyncer(client, r.store)
	if configurable, ok := r.syncer.(attachmentTextConfigurer); ok {
		configurable.SetAttachmentTextEnabled(r.cfg.AttachmentTextEnabled())
	}
	if configurable, ok := r.syncer.(channelExclusionConfigurer); ok {
		configurable.SetChannelExclusions(r.cfg.Sync.ExcludeChannelIDs, r.cfg.Sync.ExcludeChannelKinds)
	}
	if configurable, ok := r.syncer.(categoryInclusionConfigurer); ok {
		configurable.SetIncludedCategories(r.cfg.Sync.IncludeCategoryIDs)
	}
	if configurable, ok := r.syncer.(repairOffsetConfigurer); ok {
		offset, err := time.ParseDuration(r.cfg.Sync.RepairOffset)
		if err != nil {
			return configErr(fmt.Errorf("parse sync.repair_offset: %w", err))
		}
		configurable.SetRepairOffset(offset)
	}
	return nil
}

func (r *runtime) autoUpdateShare(mode shareUpdateMode) error {
	if !r.cfg.ShareEnabled() || (mode == shareUpdateConfigured && !r.cfg.Share.AutoUpdate) {
		return nil
	}
	staleAfter, err := time.ParseDuration(r.cfg.Share.StaleAfter)
	if err != nil {
		return configErr(fmt.Errorf("invalid share.stale_after: %w", err))
	}
	if mode != shareUpdateForce && !share.NeedsImport(r.ctx, r.store, staleAfter) {
		return nil
	}
	opts, err := r.shareOptions()
	if err != nil {
		return err
	}
	r.setSyncLockPhase("share pull")
	r.logger.Info("share update pulling", "repo_path", opts.RepoPath, "remote", opts.Remote)
	if err := share.Pull(r.ctx, opts); err != nil {
		return err
	}
	r.setSyncLockPhase("share import")
	exact := mode == shareUpdateForce || r.cfg.ShareUpdatesExact()
	if exact {
		_, _, err = share.Replace(r.ctx, r.store, opts)
	} else {
		_, _, err = share.MergeIfChanged(r.ctx, r.store, opts)
	}
	if errors.Is(err, share.ErrNoManifest) {
		return nil
	}
	if errors.Is(err, share.ErrReplacementRequired) && !exact {
		r.logger.Warn("share update requires forced exact reconciliation", "error", err)
		return nil
	}
	return err
}

func (r *runtime) shareOptions() (share.Options, error) {
	repoPath, err := config.ExpandPath(r.cfg.Share.RepoPath)
	if err != nil {
		return share.Options{}, configErr(err)
	}
	cacheDir, err := config.ExpandPath(r.cfg.CacheDir)
	if err != nil {
		return share.Options{}, configErr(err)
	}
	return share.Options{
		RepoPath:     repoPath,
		CacheDir:     cacheDir,
		Remote:       r.cfg.Share.Remote,
		Branch:       r.cfg.Share.Branch,
		IncludeMedia: r.cfg.ShareMediaEnabled(),
		Progress:     r.shareProgress,
	}, nil
}
