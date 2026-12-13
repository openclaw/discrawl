package discorddesktop

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/bwmarrin/discordgo"

	"github.com/openclaw/discrawl/internal/store"
)

func collectValue(snap snapshot, channelLookup map[string]store.ChannelRecord, value any, fallbackTime time.Time) {
	switch typed := value.(type) {
	case map[string]any:
		collectUserLabel(snap, typed)
		collectSelectedDirectMessageRoutes(snap, typed)
		if channel, ok := parseChannel(typed, channelLookup, snap.routes); ok {
			if channel.GuildID == "" {
				snap.pendingChannels[channel.ID] = mergeChannelRecord(snap.pendingChannels[channel.ID], channel)
			} else {
				merged := mergeChannelRecord(channelLookup[channel.ID], channel)
				merged = mergeChannelRecord(snap.pendingChannels[channel.ID], merged)
				merged = mergeChannelRecord(snap.channels[channel.ID], merged)
				delete(snap.pendingChannels, channel.ID)
				snap.channels[channel.ID] = merged
				channelLookup[channel.ID] = merged
				if merged.GuildID == DirectMessageGuildID {
					if _, ok := snap.guilds[merged.GuildID]; !ok {
						snap.guilds[merged.GuildID] = syntheticGuild(merged.GuildID, guildName(merged.GuildID))
					}
				}
			}
		}
		if message, ok := parseMessage(typed, fallbackTime, channelLookup); ok {
			snap.messages[message.Record.ID] = message
			collectThreadCreatedHint(snap, typed, message.Record)
		}
		for _, child := range typed {
			collectValue(snap, channelLookup, child, fallbackTime)
		}
	case []any:
		for _, child := range typed {
			collectValue(snap, channelLookup, child, fallbackTime)
		}
	}
}

func collectChannelRoutes(snap snapshot, data []byte) {
	for _, match := range channelRouteRE.FindAllSubmatch(data, -1) {
		if len(match) != 3 {
			continue
		}
		guildID := string(match[1])
		channelID := string(match[2])
		if !looksSnowflake(channelID) {
			continue
		}
		collectChannelRoute(snap, channelID, guildID)
	}
	for _, match := range channelIconRouteRE.FindAllSubmatch(data, -1) {
		if len(match) != 2 {
			continue
		}
		collectChannelRoute(snap, string(match[1]), DirectMessageGuildID)
	}
}

func collectSelectedDirectMessageRoutes(snap snapshot, raw map[string]any) {
	for _, candidate := range selectedChannelRouteCandidates(raw) {
		if selected, _ := candidate["selectedChannelIds"].(map[string]any); selected != nil {
			if channelID := stringField(selected, "null"); looksSnowflake(channelID) {
				collectChannelRoute(snap, channelID, DirectMessageGuildID)
			}
		}
		if guildValue, hasGuild := candidate["selectedGuildId"]; hasGuild && guildValue == nil {
			if channelID := stringField(candidate, "selectedChannelId"); looksSnowflake(channelID) {
				collectChannelRoute(snap, channelID, DirectMessageGuildID)
			}
		}
	}
}

func selectedChannelRouteCandidates(raw map[string]any) []map[string]any {
	candidates := []map[string]any{raw}
	for _, key := range []string{"_state", "state"} {
		if child, _ := raw[key].(map[string]any); child != nil {
			candidates = append(candidates, child)
		}
	}
	return candidates
}

func collectChannelRoute(snap snapshot, channelID, guildID string) {
	if !looksSnowflake(channelID) || guildID == "" {
		return
	}
	if existing, ok := snap.routes[channelID]; ok && existing != guildID {
		snap.routes[channelID] = ""
		return
	}
	snap.routes[channelID] = guildID
}

func parseChannel(raw map[string]any, channelLookup map[string]store.ChannelRecord, routes map[string]string) (store.ChannelRecord, bool) {
	id := stringField(raw, "id")
	if !looksSnowflake(id) {
		return store.ChannelRecord{}, false
	}
	if _, hasChannelID := raw["channel_id"]; hasChannelID {
		return store.ChannelRecord{}, false
	}
	typeValue, hasType := intField(raw, "type")
	name := strings.TrimSpace(stringField(raw, "name"))
	recipients, hasRecipients := raw["recipients"].([]any)
	parentID := stringField(raw, "parent_id")
	if !looksSnowflake(parentID) {
		parentID = ""
	}
	guildID := stringField(raw, "guild_id")
	isDM := guildID == "" && (typeValue == 1 || typeValue == 3 || hasRecipients)
	if !hasType && !hasRecipients && name == "" {
		return store.ChannelRecord{}, false
	}
	if isDM {
		guildID = DirectMessageGuildID
	}
	if guildID == "" && parentID != "" {
		if parent, ok := channelLookup[parentID]; ok && parent.GuildID != "" && parent.GuildID != DirectMessageGuildID {
			guildID = parent.GuildID
		} else if routed := routes[parentID]; routed != "" && routed != DirectMessageGuildID {
			guildID = routed
		}
	}
	if guildID == "" && parentID == "" {
		return store.ChannelRecord{}, false
	}
	if name == "" {
		name = recipientLabel(recipients)
	}
	if name == "" {
		if isDM {
			name = "dm-" + shortID(id)
		} else {
			name = "channel-" + shortID(id)
		}
	}
	kind := kindForChannelType(typeValue, isDM)
	threadParentID := ""
	if isThreadKind(kind) && parentID != "" {
		threadParentID = parentID
	}
	var isArchived, isLocked bool
	var archiveTimestamp string
	if meta, _ := raw["thread_metadata"].(map[string]any); meta != nil {
		isArchived = boolField(meta, "archived")
		isLocked = boolField(meta, "locked")
		archiveTimestamp = formatOptionalTime(parseDiscordTime(stringField(meta, "archive_timestamp")))
	}
	rawJSON := channelRawJSON(raw, id, guildID, name, kind)
	return store.ChannelRecord{
		ID:               id,
		GuildID:          guildID,
		ParentID:         parentID,
		Kind:             kind,
		Name:             name,
		IsArchived:       isArchived,
		IsLocked:         isLocked,
		IsPrivateThread:  kind == "thread_private",
		ThreadParentID:   threadParentID,
		ArchiveTimestamp: archiveTimestamp,
		RawJSON:          rawJSON,
	}, true
}

func isThreadKind(kind string) bool {
	return kind == "thread_announcement" || kind == "thread_public" || kind == "thread_private"
}

func isPlaceholderChannelName(name, id string) bool {
	return name == "" || name == "channel-"+shortID(id) || name == "dm-"+shortID(id)
}

func mergeChannelRecord(existing, incoming store.ChannelRecord) store.ChannelRecord {
	if existing.ID == "" {
		return incoming
	}
	if incoming.ID == "" {
		return existing
	}
	merged := incoming
	if merged.GuildID == "" {
		merged.GuildID = existing.GuildID
	}
	if existing.ParentID != "" {
		merged.ParentID = existing.ParentID
	}
	if merged.Kind == "" || merged.Kind == "desktop" || (isThreadKind(existing.Kind) && !isThreadKind(merged.Kind)) {
		merged.Kind = existing.Kind
	}
	if isPlaceholderChannelName(merged.Name, merged.ID) && !isPlaceholderChannelName(existing.Name, existing.ID) {
		merged.Name = existing.Name
	}
	if existing.ThreadParentID != "" {
		merged.ThreadParentID = existing.ThreadParentID
		if existing.ParentID == "" {
			merged.ParentID = existing.ThreadParentID
		}
	} else if existing.ParentID != "" && isThreadKind(merged.Kind) {
		merged.ThreadParentID = existing.ParentID
	}
	if isThreadKind(merged.Kind) && merged.ThreadParentID == "" && merged.ParentID != "" {
		merged.ThreadParentID = merged.ParentID
	}
	if merged.Topic == "" {
		merged.Topic = existing.Topic
	}
	if merged.Position == 0 {
		merged.Position = existing.Position
	}
	if merged.ArchiveTimestamp == "" {
		merged.ArchiveTimestamp = existing.ArchiveTimestamp
	}
	merged.IsNSFW = merged.IsNSFW || existing.IsNSFW
	merged.IsArchived = merged.IsArchived || existing.IsArchived
	merged.IsLocked = merged.IsLocked || existing.IsLocked
	merged.IsPrivateThread = merged.IsPrivateThread || existing.IsPrivateThread
	if merged.RawJSON == "" {
		merged.RawJSON = existing.RawJSON
	} else if merged.ParentID != "" {
		merged.RawJSON = withRawField(merged.RawJSON, "parent_id", merged.ParentID)
	}
	return merged
}

func applyThreadHint(existing store.ChannelRecord, threadID, guildID string, hint threadParentHint) store.ChannelRecord {
	if existing.ID == "" {
		name := firstNonEmpty(hint.name, "channel-"+shortID(threadID))
		return store.ChannelRecord{
			ID:             threadID,
			GuildID:        guildID,
			ParentID:       hint.parentID,
			Kind:           "thread_public",
			Name:           name,
			ThreadParentID: hint.parentID,
			RawJSON:        channelRawJSON(map[string]any{"type": 11, "parent_id": hint.parentID}, threadID, guildID, name, "thread_public"),
		}
	}
	updated := existing
	if updated.GuildID == "" {
		updated.GuildID = guildID
	}
	if updated.Kind == "" || updated.Kind == "desktop" {
		updated.Kind = "thread_public"
	}
	if isPlaceholderChannelName(updated.Name, threadID) && hint.name != "" {
		updated.Name = hint.name
	}
	if updated.ParentID == "" {
		if updated.ThreadParentID != "" {
			updated.ParentID = updated.ThreadParentID
		} else {
			updated.ParentID = hint.parentID
		}
	}
	if updated.ThreadParentID == "" && isThreadKind(updated.Kind) {
		if updated.ParentID != "" {
			updated.ThreadParentID = updated.ParentID
		} else {
			updated.ThreadParentID = hint.parentID
		}
	}
	if updated.RawJSON != "" {
		if updated.GuildID != "" {
			updated.RawJSON = withRawGuildID(updated.RawJSON, updated.GuildID)
		}
		if updated.ParentID != "" {
			updated.RawJSON = withRawField(updated.RawJSON, "parent_id", updated.ParentID)
		}
	}
	return updated
}

func collectThreadCreatedHint(snap snapshot, raw map[string]any, record store.MessageRecord) {
	if record.MessageType != 18 {
		return
	}
	ref, _ := raw["message_reference"].(map[string]any)
	threadID := stringField(ref, "channel_id")
	if !looksSnowflake(threadID) || threadID == record.ChannelID {
		return
	}
	recordThreadParentHint(snap, threadID, threadParentHint{
		parentID: record.ChannelID,
		guildID:  firstNonEmpty(stringField(ref, "guild_id"), record.GuildID),
		name:     strings.TrimSpace(record.Content),
	})
}

func recordThreadParentHint(snap snapshot, threadID string, hint threadParentHint) {
	if !looksSnowflake(threadID) || !looksSnowflake(hint.parentID) || threadID == hint.parentID {
		return
	}
	existing := snap.threadParents[threadID]
	if existing.parentID == "" {
		existing.parentID = hint.parentID
	}
	if existing.guildID == "" {
		existing.guildID = hint.guildID
	}
	if existing.name == "" {
		existing.name = hint.name
	}
	snap.threadParents[threadID] = existing
}

func parseMessage(raw map[string]any, fallbackTime time.Time, channels map[string]store.ChannelRecord) (store.MessageMutation, bool) {
	id := stringField(raw, "id")
	channelID := stringField(raw, "channel_id")
	if !looksSnowflake(id) || !looksSnowflake(channelID) {
		return store.MessageMutation{}, false
	}
	author, _ := raw["author"].(map[string]any)
	content, hasContent := raw["content"].(string)
	if !hasContent && len(author) == 0 {
		return store.MessageMutation{}, false
	}
	createdAt := parseDiscordTime(stringField(raw, "timestamp"))
	if createdAt.IsZero() {
		createdAt = snowflakeTime(id)
	}
	if createdAt.IsZero() {
		createdAt = fallbackTime
	}
	if createdAt.IsZero() {
		return store.MessageMutation{}, false
	}
	guildID := stringField(raw, "guild_id")
	if guildID == "" {
		if channel, ok := channels[channelID]; ok && channel.GuildID != "" {
			guildID = channel.GuildID
		}
	}
	channelName := "channel-" + shortID(channelID)
	if channel, ok := channels[channelID]; ok && channel.Name != "" {
		channelName = channel.Name
	}
	authorID := stringField(author, "id")
	authorName := firstNonEmpty(
		stringField(author, "global_name"),
		stringField(author, "display_name"),
		stringField(author, "username"),
	)
	msgType, _ := intField(raw, "type")
	editedAt := parseDiscordTime(stringField(raw, "edited_timestamp"))
	attachments := parseAttachments(raw, id, guildID, channelID, authorID)
	mentions := parseMentions(raw, id, guildID, channelID, authorID, createdAt)
	normalized := normalizeText(content, attachmentText(attachments), embedText(raw), componentText(raw), pollText(raw))
	return store.MessageMutation{
		Record: store.MessageRecord{
			ID:                id,
			GuildID:           guildID,
			ChannelID:         channelID,
			ChannelName:       channelName,
			AuthorID:          authorID,
			AuthorName:        authorName,
			MessageType:       msgType,
			CreatedAt:         createdAt.UTC().Format(time.RFC3339Nano),
			EditedAt:          formatOptionalTime(editedAt),
			Content:           content,
			NormalizedContent: normalized,
			ReplyToMessageID:  messageReferenceID(raw),
			Pinned:            boolField(raw, "pinned"),
			HasAttachments:    len(attachments) > 0,
			RawJSON:           messageRawJSON(raw, id, guildID, channelID, authorID),
		},
		EventType:   "wiretap",
		PayloadJSON: messageRawJSON(raw, id, guildID, channelID, authorID),
		Options: store.WriteOptions{
			AppendEvent:            true,
			EnqueueEmbedding:       false,
			PreserveNewer:          true,
			DeduplicateEvent:       true,
			DeduplicateObservation: true,
		},
		Attachments: attachments,
		Mentions:    mentions,
	}, true
}

func parseAttachments(raw map[string]any, messageID, guildID, channelID, authorID string) []store.AttachmentRecord {
	items, _ := raw["attachments"].([]any)
	out := make([]store.AttachmentRecord, 0, len(items))
	for i, item := range items {
		attachment, _ := item.(map[string]any)
		if len(attachment) == 0 {
			continue
		}
		id := stringField(attachment, "id")
		if id == "" {
			id = fmt.Sprintf("%s:%d", messageID, i)
		}
		out = append(out, store.AttachmentRecord{
			AttachmentID: id,
			MessageID:    messageID,
			GuildID:      guildID,
			ChannelID:    channelID,
			AuthorID:     authorID,
			Filename:     firstNonEmpty(stringField(attachment, "filename"), id),
			ContentType:  stringField(attachment, "content_type"),
			Size:         int64Field(attachment, "size"),
			URL:          stringField(attachment, "url"),
			ProxyURL:     stringField(attachment, "proxy_url"),
		})
	}
	return out
}

func parseMentions(raw map[string]any, messageID, guildID, channelID, authorID string, eventAt time.Time) []store.MentionEventRecord {
	// Match bot sync (syncer.extractMentions): users from mentions, roles
	// from mention_roles, one row per target.
	items, _ := raw["mentions"].([]any)
	roles, _ := raw["mention_roles"].([]any)
	at := eventAt.UTC().Format(time.RFC3339Nano)
	out := make([]store.MentionEventRecord, 0, len(items)+len(roles))
	seen := make(map[string]struct{}, len(items)+len(roles))
	add := func(targetType, id, name string) {
		key := targetType + ":" + id
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, store.MentionEventRecord{
			MessageID:  messageID,
			GuildID:    guildID,
			ChannelID:  channelID,
			AuthorID:   authorID,
			TargetType: targetType,
			TargetID:   id,
			TargetName: name,
			EventAt:    at,
		})
	}
	for _, item := range items {
		mention, _ := item.(map[string]any)
		if id := stringField(mention, "id"); id != "" {
			add("user", id, firstNonEmpty(stringField(mention, "global_name"), stringField(mention, "username")))
		}
	}
	for _, item := range roles {
		if id, _ := item.(string); strings.TrimSpace(id) != "" {
			add("role", strings.TrimSpace(id), "")
		}
	}
	return out
}

func attachmentText(attachments []store.AttachmentRecord) []string {
	out := make([]string, 0, len(attachments))
	for _, attachment := range attachments {
		out = append(out, attachment.Filename)
	}
	return out
}

func embedText(raw map[string]any) []string {
	// Same embed fields as bot sync (messagetext.Parts).
	items, _ := raw["embeds"].([]any)
	out := []string{}
	add := func(value string) {
		if value = strings.TrimSpace(value); value != "" {
			out = append(out, value)
		}
	}
	for _, item := range items {
		embed, _ := item.(map[string]any)
		author, _ := embed["author"].(map[string]any)
		add(stringField(author, "name"))
		add(stringField(embed, "title"))
		add(stringField(embed, "description"))
		fields, _ := embed["fields"].([]any)
		for _, field := range fields {
			value, _ := field.(map[string]any)
			add(stringField(value, "name"))
			add(stringField(value, "value"))
		}
		footer, _ := embed["footer"].(map[string]any)
		add(stringField(footer, "text"))
	}
	return out
}

// pollText collects a poll's question and answer text, as bot sync does.
func pollText(raw map[string]any) []string {
	poll, _ := raw["poll"].(map[string]any)
	out := []string{}
	question, _ := poll["question"].(map[string]any)
	if text := strings.TrimSpace(stringField(question, "text")); text != "" {
		out = append(out, text)
	}
	answers, _ := poll["answers"].([]any)
	for _, item := range answers {
		answer, _ := item.(map[string]any)
		media, _ := answer["poll_media"].(map[string]any)
		if text := strings.TrimSpace(stringField(media, "text")); text != "" {
			out = append(out, text)
		}
	}
	return out
}

// componentText collects the visible text of a Components V2 message, whose
// whole body is its component tree.
func componentText(raw map[string]any) []string {
	flags, _ := intField(raw, "flags")
	if discordgo.MessageFlags(flags)&discordgo.MessageFlagsIsComponentsV2 == 0 {
		return nil
	}
	return appendComponentText(nil, raw["components"])
}

func appendComponentText(out []string, value any) []string {
	items, _ := value.([]any)
	for _, item := range items {
		component, _ := item.(map[string]any)
		componentType, _ := intField(component, "type")
		switch discordgo.ComponentType(componentType) {
		case discordgo.TextDisplayComponent:
			out = append(out, stringField(component, "content"))
		case discordgo.ButtonComponent:
			out = append(out, stringField(component, "label"), stringField(component, "url"))
		case discordgo.ThumbnailComponent:
			out = append(out, stringField(component, "description"))
		case discordgo.MediaGalleryComponent:
			galleryItems, _ := component["items"].([]any)
			for _, galleryItem := range galleryItems {
				media, _ := galleryItem.(map[string]any)
				out = append(out, stringField(media, "description"))
			}
		case discordgo.SectionComponent:
			out = appendComponentText(out, component["components"])
			out = appendComponentText(out, []any{component["accessory"]})
		case discordgo.ContainerComponent, discordgo.ActionsRowComponent:
			out = appendComponentText(out, component["components"])
		}
	}
	return out
}

func normalizeText(parts ...any) string {
	flat := []string{}
	for _, part := range parts {
		switch typed := part.(type) {
		case string:
			if text := cleanText(typed); text != "" {
				flat = append(flat, text)
			}
		case []string:
			for _, item := range typed {
				if text := cleanText(item); text != "" {
					flat = append(flat, text)
				}
			}
		}
	}
	return strings.Join(flat, "\n")
}

func cleanText(raw string) string {
	raw = strings.ToValidUTF8(raw, "")
	var b strings.Builder
	spacePending := false
	for _, r := range raw {
		switch {
		case r == '\u200b' || r == '\u200c' || r == '\u200d' || r == '\ufeff':
			continue
		case unicode.IsSpace(r):
			// Checked before IsControl: "\n", "\t" and "\r" are controls too, and dropping
			// them would weld the words on either side into one unsearchable token.
			spacePending = b.Len() > 0
		case unicode.IsControl(r):
			continue
		default:
			if spacePending {
				b.WriteByte(' ')
				spacePending = false
			}
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func messageReferenceID(raw map[string]any) string {
	ref, _ := raw["message_reference"].(map[string]any)
	return stringField(ref, "message_id")
}

func syntheticGuild(id, name string) store.GuildRecord {
	raw := marshalJSONString(map[string]any{
		"id":     id,
		"name":   name,
		"source": "discord_desktop",
	}, "{}")
	return store.GuildRecord{ID: id, Name: name, RawJSON: raw}
}

func syntheticChannel(id, guildID, name string) store.ChannelRecord {
	if name == "" {
		name = "channel-" + shortID(id)
	}
	raw := marshalJSONString(map[string]any{
		"id":       id,
		"guild_id": guildID,
		"name":     name,
		"source":   "discord_desktop",
	}, "{}")
	kind := "text"
	if guildID == DirectMessageGuildID {
		kind = "dm"
		if strings.Contains(name, ", ") {
			kind = "group_dm"
		}
	}
	return store.ChannelRecord{ID: id, GuildID: guildID, Kind: kind, Name: name, RawJSON: raw}
}

func guildName(id string) string {
	switch id {
	case DirectMessageGuildID:
		return DirectMessageGuildName
	default:
		return "Discord Desktop Guild " + id
	}
}

func kindForChannelType(typeValue int, dm bool) string {
	if dm {
		if typeValue == 3 {
			return "group_dm"
		}
		return "dm"
	}
	switch typeValue {
	case 0:
		return "text"
	case 5:
		return "announcement"
	case 10:
		return "thread_announcement"
	case 11:
		return "thread_public"
	case 12:
		return "thread_private"
	case 15:
		return "forum"
	default:
		return "desktop"
	}
}

func channelRawJSON(raw map[string]any, id, guildID, name, kind string) string {
	payload := map[string]any{
		"id":       id,
		"guild_id": guildID,
		"name":     name,
		"kind":     kind,
		"source":   "discord_desktop",
		"type":     raw["type"],
	}
	if parentID := stringField(raw, "parent_id"); looksSnowflake(parentID) {
		payload["parent_id"] = parentID
	}
	return marshalJSONString(payload, "{}")
}

func messageRawJSON(raw map[string]any, id, guildID, channelID, authorID string) string {
	payload := map[string]any{
		"id":                 id,
		"guild_id":           guildID,
		"channel_id":         channelID,
		"author_id":          authorID,
		"source":             "discord_desktop",
		"type":               raw["type"],
		"timestamp":          raw["timestamp"],
		"edited_timestamp":   raw["edited_timestamp"],
		"message_reference":  raw["message_reference"],
		"attachment_count":   lenArray(raw["attachments"]),
		"mention_count":      lenArray(raw["mentions"]),
		"desktop_cache_note": "raw desktop cache payload intentionally not stored",
	}
	if author := sanitizedRawAuthor(raw, authorID); len(author) > 0 {
		payload["author"] = author
	}
	return marshalJSONString(payload, "{}")
}

func recipientLabel(items []any) string {
	names := []string{}
	for _, item := range items {
		recipient, _ := item.(map[string]any)
		name := firstNonEmpty(
			stringField(recipient, "global_name"),
			stringField(recipient, "display_name"),
			stringField(recipient, "username"),
		)
		if name != "" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func parseDiscordTime(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC()
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC()
	}
	return time.Time{}
}

func snowflakeTime(id string) time.Time {
	value, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		return time.Time{}
	}
	ms := int64((value >> 22) + 1420070400000)
	return time.UnixMilli(ms).UTC()
}

func formatOptionalTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func looksSnowflake(value string) bool {
	if len(value) < 12 || len(value) > 24 {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func shortID(id string) string {
	if len(id) <= 6 {
		return id
	}
	return id[len(id)-6:]
}

func stringField(raw map[string]any, key string) string {
	value, ok := raw[key]
	if !ok || value == nil {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		return typed.String()
	default:
		return ""
	}
}

func intField(raw map[string]any, key string) (int, bool) {
	value, ok := raw[key]
	if !ok || value == nil {
		return 0, false
	}
	switch typed := value.(type) {
	case float64:
		return int(typed), true
	case int:
		return typed, true
	case json.Number:
		i, err := typed.Int64()
		return int(i), err == nil
	default:
		return 0, false
	}
}

func int64Field(raw map[string]any, key string) int64 {
	value, ok := raw[key]
	if !ok || value == nil {
		return 0
	}
	switch typed := value.(type) {
	case float64:
		return int64(typed)
	case int64:
		return typed
	case int:
		return int64(typed)
	case json.Number:
		i, _ := typed.Int64()
		return i
	default:
		return 0
	}
}

func boolField(raw map[string]any, key string) bool {
	value, _ := raw[key].(bool)
	return value
}

func lenArray(value any) int {
	items, _ := value.([]any)
	return len(items)
}

func firstNonEmpty(items ...string) string {
	for _, item := range items {
		if strings.TrimSpace(item) != "" {
			return strings.TrimSpace(item)
		}
	}
	return ""
}

func mapValues[M ~map[string]T, T any](m M) []T {
	out := make([]T, 0, len(m))
	for _, value := range m {
		out = append(out, value)
	}
	return out
}

func marshalJSONString(value any, fallback string) string {
	raw, err := json.Marshal(value)
	if err != nil {
		return fallback
	}
	return string(raw)
}
