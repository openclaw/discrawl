package discorddesktop

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/openclaw/discrawl/internal/store"
)

type fileSource int

const (
	fileSourceContext fileSource = iota
	fileSourceCacheData
)

type fileCandidate struct {
	absPath     string
	relPath     string
	relKey      string
	source      fileSource
	info        fs.FileInfo
	fingerprint fileFingerprint
}

func scanAndImport(ctx context.Context, st *store.Store, opts Options, state scanState) (Stats, error) {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	root := strings.TrimSpace(opts.Path)
	if root == "" {
		root = DefaultPath()
	}
	stats := Stats{Path: root, FullCache: opts.FullCache, StartedAt: now().UTC()}
	rootFS, err := os.OpenRoot(root)
	if err != nil {
		stats.FinishedAt = now().UTC()
		return stats, ignoreCacheFileError(err)
	}
	defer func() { _ = rootFS.Close() }()
	run := newImportRun(ctx, st, opts, state, rootFS, &stats)
	contextFiles, cacheFiles, err := discoverCandidates(ctx, root, rootFS, opts, state, run.base, &stats)
	if err != nil {
		stats.FinishedAt = now().UTC()
		return stats, err
	}
	fullScan := len(state.previous) == 0
	if fullScan && !opts.DryRun {
		if err := st.DeleteGuildData(ctx, "@unknown"); err != nil {
			stats.FinishedAt = now().UTC()
			return stats, err
		}
	}
	if err := collectCacheRouteHints(ctx, rootFS, cacheFiles, run.base); err != nil {
		stats.FinishedAt = now().UTC()
		return stats, err
	}
	run.base.moreBatches = len(cacheFiles) > 0
	if err := run.scanBatch(contextFiles, run.base, false); err != nil {
		stats.FinishedAt = now().UTC()
		return stats, err
	}
	if err := run.scanCacheBatches(cacheFiles); err != nil {
		stats.FinishedAt = now().UTC()
		return stats, err
	}
	// Wait for all channel details before using a navigation hint to change
	// the scope of an existing conversation.
	scopeChanged, err := writeRouteCorrections(ctx, st, run.base.routes, run.channelLookup, opts.DryRun)
	if err != nil {
		stats.FinishedAt = now().UTC()
		return stats, err
	}
	if err := run.retryPending(scopeChanged); err != nil {
		stats.FinishedAt = now().UTC()
		return stats, err
	}
	if !opts.DryRun {
		if !maps.Equal(state.saved, state.current) {
			if err := saveFileIndex(ctx, st, state.current, stats); err != nil {
				stats.FinishedAt = now().UTC()
				return stats, err
			}
			stats.Checkpoints++
		}
		if err := st.DeleteOrphanChannels(ctx, DirectMessageGuildID); err != nil {
			stats.FinishedAt = now().UTC()
			return stats, err
		}
	}
	stats.FinishedAt = now().UTC()
	return stats, nil
}

func scanFullCache(ctx context.Context, st *store.Store, opts Options, state scanState) (Stats, snapshot, scanTotals, error) {
	state.channels = maps.Clone(state.channels)
	totals := newScanTotals()
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	root := strings.TrimSpace(opts.Path)
	if root == "" {
		root = DefaultPath()
	}
	maxBytes := opts.MaxFileBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxFileBytes
	}
	stats := Stats{Path: root, FullCache: true, StartedAt: now().UTC()}
	snap := newSnapshot()
	messageSources := map[string][]messageSource{}
	channelSources := map[string][]string{}
	rootFS, err := os.OpenRoot(root)
	if err != nil {
		stats.FinishedAt = now().UTC()
		return stats, snap, totals, ignoreCacheFileError(err)
	}
	defer func() { _ = rootFS.Close() }()
	if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return ignoreCacheFileError(err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if entry.IsDir() {
			if shouldSkipDir(entry.Name()) && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		stats.FilesVisited++
		info, err := entry.Info()
		if err != nil {
			stats.FilesSkipped++
			return ignoreCacheFileError(err)
		}
		if !isCandidateFile(path) || info.Size() <= 0 || info.Size() > maxBytes {
			stats.FilesSkipped++
			return nil
		}
		relPath, err := filepath.Rel(root, path)
		if err != nil {
			stats.FilesSkipped++
			return ignoreCacheFileError(err)
		}
		relKey := filepath.ToSlash(relPath)
		fingerprint := fileFingerprint{
			Size:      info.Size(),
			ModUnixNS: info.ModTime().UnixNano(),
		}
		if previous, ok := state.previous[relKey]; ok && sameFileFingerprint(previous, fingerprint) && isImportedFingerprint(previous) {
			state.current[relKey] = previous
			stats.FilesUnchanged++
			previous.restoreRoutes(snap)
			return nil
		}
		state.current[relKey] = skippedFingerprint(fingerprint)
		data, err := rootFS.ReadFile(relPath)
		if err != nil {
			stats.FilesSkipped++
			return ignoreCacheFileError(err)
		}
		fileSnap := snap
		fileSnap.messages = make(map[string]store.MessageMutation)
		fileSnap.pendingChannels = make(map[string]store.ChannelRecord)
		fileSnap.startFile(state.previous[relKey], fingerprint)
		if err := scanFileData(ctx, data, info, maxBytes, fileSnap, state.channels, &stats, &fingerprint); err != nil {
			return err
		}
		snap.mergeFileMessages(fileSnap, messageSources, relKey)
		for id, channel := range fileSnap.pendingChannels {
			snap.pendingChannels[id] = mergeChannelRecord(snap.pendingChannels[id], channel)
			channelSources[id] = append(channelSources[id], relKey)
		}
		state.current[relKey] = importedFingerprint(fingerprint)
		return nil
	}); err != nil {
		return stats, snap, totals, err
	}
	if err := resolveStoredScope(ctx, st, snap, state.channels); err != nil {
		return stats, snap, totals, err
	}
	if err := applyDMRoutes(ctx, st, snap, state.channels); err != nil {
		return stats, snap, totals, err
	}
	pending := map[string][]string{}
	for id := range finalizeSnapshot(snap, state.channels, totals, &stats, true) {
		for _, source := range messageSources[id] {
			pending[source.key] = append(pending[source.key], id)
		}
	}
	snap.selectEvents(messageSources, nil)
	for id := range snap.pendingChannels {
		for _, key := range channelSources[id] {
			pending[key] = append(pending[key], pendingChannelPrefix+id)
		}
	}
	for key, ids := range pending {
		sort.Strings(ids)
		fingerprint := skippedFingerprint(state.current[key])
		// A full scan publishes events even for partially resolved files.
		// Remember that transition once when switching from incremental mode.
		fingerprint.Status = fileStatusFullPending
		fingerprint.PendingIDs = strings.Join(ids, ",")
		state.current[key] = fingerprint
	}
	stats.FinishedAt = now().UTC()
	return stats, snap, totals, nil
}

func discoverCandidates(ctx context.Context, root string, rootFS *os.Root, opts Options, state scanState, snap snapshot, stats *Stats) ([]fileCandidate, []fileCandidate, error) {
	var contextFiles []fileCandidate
	var cacheFiles []fileCandidate
	maxBytes := opts.MaxFileBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxFileBytes
	}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return ignoreCacheFileError(err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if entry.IsDir() {
			if shouldSkipDir(entry.Name()) && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		stats.FilesVisited++
		info, err := entry.Info()
		if err != nil {
			stats.FilesSkipped++
			return ignoreCacheFileError(err)
		}
		if !isCandidateFile(path) || info.Size() <= 0 || info.Size() > maxBytes {
			stats.FilesSkipped++
			return nil
		}
		relPath, err := filepath.Rel(root, path)
		if err != nil {
			stats.FilesSkipped++
			return ignoreCacheFileError(err)
		}
		relKey := filepath.ToSlash(relPath)
		fingerprint := fileFingerprint{
			Size:      info.Size(),
			ModUnixNS: info.ModTime().UnixNano(),
		}
		candidate := fileCandidate{
			absPath:     path,
			relPath:     relPath,
			relKey:      relKey,
			source:      sourceForPath(root, path, relPath),
			info:        info,
			fingerprint: fingerprint,
		}
		if candidate.source == fileSourceCacheData {
			if previous, ok := state.previous[relKey]; ok && sameFileFingerprint(previous, fingerprint) {
				// Earlier batches may checkpoint v4 before this file is rechecked.
				state.current[relKey] = previous
				if isImportedFingerprint(previous) {
					stats.FilesUnchanged++
					previous.restoreRoutes(snap)
					return nil
				}
				if previous.Status == fileStatusRecheck || previous.PendingIDs != "" {
					cacheFiles = append(cacheFiles, candidate)
					return nil
				}
			}
			if !opts.FullCache {
				ok, err := cacheFileHasRouteHint(rootFS, relPath)
				if err != nil {
					stats.FilesSkipped++
					return ignoreCacheFileError(err)
				}
				if !ok {
					state.current[relKey] = skippedFingerprint(fingerprint)
					stats.FilesSkipped++
					stats.CacheFilesFastSkipped++
					return nil
				}
			}
			cacheFiles = append(cacheFiles, candidate)
			return nil
		}
		if previous, ok := state.previous[relKey]; ok && sameFileFingerprint(previous, fingerprint) && isImportedFingerprint(previous) {
			state.current[relKey] = previous
			stats.FilesUnchanged++
			previous.restoreRoutes(snap)
			return nil
		}
		contextFiles = append(contextFiles, candidate)
		return nil
	})
	return contextFiles, cacheFiles, err
}

type messageSource struct {
	key       string
	payload   string
	channelID string
	guildID   string
}

type scannedFiles struct {
	files          []fileCandidate
	messageSources map[string][]messageSource
	channelSources map[string][]string
}

func (r *importRun) scanCandidates(candidates []fileCandidate, snap snapshot) (scannedFiles, error) {
	result := scannedFiles{
		messageSources: make(map[string][]messageSource),
		channelSources: make(map[string][]string),
	}
	maxBytes := r.opts.MaxFileBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxFileBytes
	}
	fileSnap := snap
	fileSnap.messages = make(map[string]store.MessageMutation)
	fileSnap.pendingChannels = make(map[string]store.ChannelRecord)
	for _, candidate := range candidates {
		if err := r.ctx.Err(); err != nil {
			return result, err
		}
		data, err := r.rootFS.ReadFile(candidate.relPath)
		if err != nil {
			r.stats.FilesSkipped++
			if err := ignoreCacheFileError(err); err != nil {
				return result, err
			}
			continue
		}
		clear(fileSnap.messages)
		clear(fileSnap.pendingChannels)
		prior := r.state.checkpoint(candidate.relKey)
		fileSnap.startFile(prior, candidate.fingerprint)
		if err := scanFileData(r.ctx, data, candidate.info, maxBytes, fileSnap, r.channelLookup, r.stats, &candidate.fingerprint); err != nil {
			return result, err
		}
		snap.mergeFileMessages(fileSnap, result.messageSources, candidate.relKey)
		for id, channel := range fileSnap.pendingChannels {
			snap.pendingChannels[id] = mergeChannelRecord(snap.pendingChannels[id], channel)
			result.channelSources[id] = append(result.channelSources[id], candidate.relKey)
		}
		result.files = append(result.files, candidate)
	}
	return result, nil
}

func scanFileData(ctx context.Context, data []byte, info fs.FileInfo, maxBytes int64, snap snapshot, channelLookup map[string]store.ChannelRecord, stats *Stats, fingerprint *fileFingerprint) error {
	stats.FilesScanned++
	stats.BytesScanned += int64(len(data))
	snap.fileRoutes = make(map[string]channelRoute)
	route, body, simple := cacheEntryParts(data)
	collectChannelRoutes(snap, bytes.ToValidUTF8(route, nil))
	objects := extractJSONValues(bytes.ToValidUTF8(body, nil))
	// Only the Chromium entry key can scope a search response. A URL in
	// message text must never reclassify other cached messages.
	var searchGuild string
	if simple {
		if match := guildSearchKeyRE.FindSubmatch(route); match != nil {
			searchGuild = string(match[1])
		}
	}
	for _, payload := range extractGzipPayloads(body, maxBytes) {
		if err := ctx.Err(); err != nil {
			return err
		}
		text := bytes.ToValidUTF8(payload, nil)
		objects = append(objects, extractJSONValues(text)...)
	}
	stats.JSONObjects += len(objects)
	for _, raw := range objects {
		if err := ctx.Err(); err != nil {
			return err
		}
		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			continue
		}
		if searchGuild != "" {
			response, _ := value.(map[string]any)
			groups, _ := response["messages"].([]any)
			for _, group := range groups {
				hits, _ := group.([]any)
				for _, hit := range hits {
					message, _ := hit.(map[string]any)
					if id := stringField(message, "channel_id"); looksSnowflake(id) {
						snap.recordRoute(id, channelRoute{Scope: searchGuild, VerifiedGuild: true})
					}
				}
			}
		}
		collectValue(snap, channelLookup, value, info.ModTime().UTC())
	}
	if len(snap.fileRoutes) > 0 {
		fingerprint.Routes = marshalJSONString(snap.fileRoutes, "")
	}
	return nil
}

func collectCacheRouteHints(ctx context.Context, rootFS *os.Root, candidates []fileCandidate, snap snapshot) error {
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := readFilePrefix(rootFS, candidate.relPath)
		if err != nil {
			if err := ignoreCacheFileError(err); err != nil {
				return err
			}
			continue
		}
		collectChannelRoutes(snap, bytes.ToValidUTF8(data, nil))
	}
	return nil
}

func sourceForPath(root, path, relPath string) fileSource {
	if isRouteFilteredCachePath(root, path, relPath) {
		return fileSourceCacheData
	}
	return fileSourceContext
}

func isRouteFilteredCachePath(root, path, relPath string) bool {
	cleanRoot := filepath.ToSlash(root)
	cleanPath := filepath.ToSlash(path)
	cleanRel := filepath.ToSlash(relPath)
	return filepath.Base(cleanRoot) == "Cache_Data" ||
		filepath.Base(cleanRoot) == "CacheStorage" ||
		strings.Contains(cleanPath, "/Cache/Cache_Data/") ||
		strings.Contains(cleanPath, "/Service Worker/CacheStorage/") ||
		strings.HasPrefix(cleanRel, "Cache_Data/") ||
		strings.HasPrefix(cleanRel, "Service Worker/CacheStorage/")
}

func cacheFileHasRouteHint(rootFS *os.Root, relPath string) (bool, error) {
	data, err := readFilePrefix(rootFS, relPath)
	if err != nil {
		return false, err
	}
	return channelRouteRE.Match(data) ||
		apiChannelRouteRE.Match(data) ||
		apiGuildRouteRE.Match(data) ||
		channelIconRouteRE.Match(data), nil
}

// Chromium's SimpleFileHeader precedes the key with a binary hash. Its
// bytes can look like JSON or gzip, so use the length at offset 12.
func cacheEntryParts(data []byte) (route, body []byte, simple bool) {
	const headerSize = 24
	if len(data) < 8 || binary.LittleEndian.Uint64(data) != 0xfcfb6d1ba7725c30 {
		return data, data, false
	}
	if len(data) < headerSize {
		return nil, nil, true
	}
	size := binary.LittleEndian.Uint32(data[12:])
	if uint64(size) > uint64(len(data)-headerSize) {
		return nil, nil, true
	}
	end := headerSize + int(size)
	key := data[headerSize:end]
	// Partitioned keys put site information before the resource URL.
	if bytes.HasPrefix(key, []byte("1/0/_dk_")) {
		key = key[bytes.LastIndexByte(key, ' ')+1:]
	} else {
		key = bytes.TrimPrefix(key, []byte("1/0/"))
	}
	return key, data[end:], true
}

func readFilePrefix(rootFS *os.Root, relPath string) ([]byte, error) {
	file, err := rootFS.Open(relPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, cacheSniffBytes))
	if err != nil {
		return nil, err
	}
	route, _, _ := cacheEntryParts(data)
	return route, nil
}

func ignoreCacheFileError(error) error {
	return nil
}

func extractGzipPayloads(data []byte, maxBytes int64) [][]byte {
	var out [][]byte
	for offset := range len(data) - 1 {
		if data[offset] != 0x1f || data[offset+1] != 0x8b {
			continue
		}
		reader, err := gzip.NewReader(bytes.NewReader(data[offset:]))
		if err != nil {
			continue
		}
		reader.Multistream(false)
		payload, readErr := io.ReadAll(io.LimitReader(reader, maxBytes+1))
		closeErr := reader.Close()
		if readErr != nil || closeErr != nil || int64(len(payload)) > maxBytes {
			continue
		}
		out = append(out, payload)
	}
	return out
}

func extractJSONValues(data []byte) [][]byte {
	candidate := bytes.TrimSpace(data)
	if len(candidate) <= maxObjectBytes && len(candidate) > 0 && json.Valid(candidate) {
		switch candidate[0] {
		case '{', '[':
			return [][]byte{append([]byte(nil), candidate...)}
		}
	}
	return extractJSONObjects(data)
}

func extractJSONObjects(data []byte) [][]byte {
	var out [][]byte
	depth := 0
	start := -1
	inString := false
	escaped := false
	for i, b := range data {
		if inString {
			if escaped {
				escaped = false
				continue
			}
			switch b {
			case '\\':
				escaped = true
			case '"':
				inString = false
			}
			continue
		}
		switch b {
		case '"':
			if depth > 0 {
				inString = true
			}
		case '{':
			if depth == 0 {
				start = i
			}
			depth++
		case '}':
			if depth == 0 {
				continue
			}
			depth--
			if depth == 0 && start >= 0 {
				if i-start+1 <= maxObjectBytes {
					candidate := bytes.TrimSpace(data[start : i+1])
					if json.Valid(candidate) {
						out = append(out, append([]byte(nil), candidate...))
					}
				}
				start = -1
			}
		}
	}
	return out
}

func shouldSkipDir(name string) bool {
	switch strings.ToLower(name) {
	case "blob_storage", "component_crx_cache", "crashpad", "dawngraphitecache",
		"dawnwebgpucache", "download_cache", "gpucache", "gpu-cache",
		"shadercache", "spellcheck", "videodecodestats", "widevinecdm":
		return true
	default:
		return false
	}
}

func isCandidateFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".ldb", ".log", ".json", ".txt":
		return true
	default:
		clean := filepath.ToSlash(path)
		return strings.Contains(clean, "/Cache/Cache_Data/") ||
			strings.Contains(clean, "/Service Worker/CacheStorage/") ||
			strings.Contains(clean, "/WebStorage/")
	}
}
