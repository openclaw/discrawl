package cli

import (
	"errors"
	"slices"
	"strings"

	"github.com/openclaw/discrawl/internal/syncer"
)

func (r *runtime) syncMessagesQuery(channel, guild, guilds string) error {
	if r.syncer == nil {
		return usageErr(errors.New("messages --sync requires Discord access"))
	}
	opts, err := r.messageSyncOptions(channel, guild, guilds)
	if err != nil {
		return usageErr(err)
	}
	_, err = r.syncer.Sync(r.ctx, opts)
	return err
}

func (r *runtime) messageSyncOptions(channel, guild, guilds string) (syncer.SyncOptions, error) {
	requestedGuilds := r.resolveSyncGuilds(guild, guilds)
	opts := syncer.SyncOptions{
		GuildIDs:    requestedGuilds,
		Concurrency: r.cfg.Sync.Concurrency,
	}

	channelFilter := normalizeChannelQuery(channel)
	if channelFilter == "" {
		if len(opts.GuildIDs) == 0 {
			return opts, errors.New("messages --sync needs --channel or --guild")
		}
		return opts, nil
	}
	if isDiscordID(channelFilter) {
		opts.ChannelIDs = []string{channelFilter}
		return opts, nil
	}

	resolution, err := r.resolveLocalChannel(channelFilter, requestedGuilds)
	if err != nil {
		if resolution.Status == "not_found" && len(requestedGuilds) > 0 {
			return opts, nil
		}
		return opts, err
	}
	opts.ChannelIDs = []string{resolution.Selected.ChannelID}
	if len(requestedGuilds) == 0 {
		opts.GuildIDs = []string{resolution.Selected.GuildID}
	}
	return opts, nil
}

func isDiscordID(raw string) bool {
	if len(raw) < 16 {
		return false
	}
	for _, ch := range raw {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

// Choose services only after parsing. A value such as "--dm" can be a literal
// author or search term, not an instruction to skip refreshing the archive.
func (r *runtime) withMessageQuery(dm, syncNow bool, fn func() error) error {
	if r.configuredForCloudReadOnly() {
		return r.withConfig(fn)
	}
	if syncNow {
		return r.withMessagesSyncServices(fn)
	}
	return r.withLocalStoreRead(!dm, fn)
}

func boolFlagEnabled(args []string, names ...string) bool {
	for _, arg := range slices.Backward(args) {
		name, value, explicit := strings.Cut(arg, "=")
		if !slices.Contains(names, name) {
			continue
		}
		if !explicit {
			return true
		}
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "1", "t", "true", "y", "yes", "on":
			return true
		}
		return false
	}
	return false
}

func hasHelpArg(args []string) bool {
	for _, arg := range args {
		if arg == "help" || arg == "--help" || arg == "-h" {
			return true
		}
	}
	return false
}

func hasHelpFlag(args []string) bool {
	for _, arg := range args {
		if arg == "--" {
			return false
		}
		if arg == "--help" || arg == "-h" {
			return true
		}
	}
	return false
}
