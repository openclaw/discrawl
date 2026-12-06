package discord

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/bwmarrin/discordgo"
)

func (c *Client) archivePermissions(ctx context.Context, channelID string) (int64, error) {
	reqCtx, cancel := c.requestContext(ctx)
	defer cancel()
	// Use current REST roles and overwrites, not a stale Gateway permission cache.
	rest, err := discordgo.New(c.session.Token)
	if err != nil {
		return 0, err
	}
	rest.Client, rest.Ratelimiter = c.session.Client, c.session.Ratelimiter
	rest.UserAgent, rest.MaxRestRetries = c.session.UserAgent, c.session.MaxRestRetries
	rest.ShouldRetryOnRateLimit, rest.LogLevel = c.session.ShouldRetryOnRateLimit, -1
	self, err := rest.User("@me", discordgo.WithContext(reqCtx))
	if err != nil {
		return 0, err
	}
	return rest.UserChannelPermissions(self.ID, channelID, discordgo.WithContext(reqCtx))
}

func (c *Client) joinedPrivateArchives(ctx context.Context, channelID string) ([]*discordgo.Channel, error) {
	var out []*discordgo.Channel
	before := ""
	var previous uint64
	for {
		query := url.Values{"limit": {"100"}}
		if before != "" {
			query.Set("before", before)
		}
		uri := discordgo.EndpointChannel(channelID) + "/users/@me/threads/archived/private?" + query.Encode()
		reqCtx, cancel := c.requestContext(ctx)
		body, err := c.session.RequestWithBucketID(http.MethodGet, uri, nil, uri, discordgo.WithContext(reqCtx))
		cancel()
		if err != nil {
			return nil, err
		}
		var list discordgo.ThreadsList
		if err := discordgo.Unmarshal(body, &list); err != nil {
			return nil, fmt.Errorf("%w: %w", discordgo.ErrJSONUnmarshal, err)
		}
		if len(list.Threads) == 0 && list.HasMore {
			return nil, errors.New("joined private archive page is empty before completion")
		}
		for _, thread := range list.Threads {
			if thread == nil {
				return nil, errors.New("joined private archive page has nil thread")
			}
			id, err := strconv.ParseUint(thread.ID, 10, 64)
			if err != nil || id == 0 || strconv.FormatUint(id, 10) != thread.ID {
				return nil, errors.New("joined private archive page has invalid thread id")
			}
			if previous != 0 && id >= previous {
				return nil, errors.New("joined private archive page cursor did not advance")
			}
			previous, before = id, thread.ID
			out = append(out, thread)
		}
		if !list.HasMore {
			return out, nil
		}
		// Joined archives are ordered by creation ID, not archive time. Scan
		// every page so old threads joined or archived later are discovered.
	}
}
