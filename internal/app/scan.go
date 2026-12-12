package app

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"fontlens/internal/fonts"
	"fontlens/internal/localize"
	"fontlens/internal/store"
)

type scanReader struct {
	store   *store.Store
	cache   *store.FaceCache
	pending []store.FaceRecord
}

type faceLookup struct {
	record store.FaceRecord
	hit    bool
	err    error
}

func (reader *scanReader) prefetch(ctx context.Context, paths []string) {
	if reader.store != nil {
		reader.cache, _ = reader.store.LoadFaces(ctx, paths...)
	}
}

func (reader *scanReader) lookup(path string) faceLookup {
	info, err := os.Stat(path)
	if err != nil {
		return faceLookup{err: err}
	}
	record := store.FaceRecord{Path: path, Size: info.Size(), Modified: info.ModTime().UnixNano()}
	var hit bool
	if reader.cache != nil {
		hit = reader.cache.Lookup(&record)
	} else if reader.store != nil {
		record.Faces, hit = reader.store.Faces(path, record.Size, record.Modified)
	}
	return faceLookup{record: record, hit: hit}
}

func (reader *scanReader) read(ctx context.Context, lookup faceLookup) ([]fonts.Entry, error) {
	record := lookup.record
	if lookup.err != nil || lookup.hit {
		return record.Faces, lookup.err
	}
	faces, err := fonts.ReadIndexContext(ctx, record.Path)
	if err != nil {
		return nil, err
	}
	record.Faces = faces
	if len(faces) > 0 {
		record.Size, record.Modified = faces[0].Size, faces[0].Modified
	}
	if reader.store != nil {
		reader.pending = append(reader.pending, record)
		if len(reader.pending) >= 128 {
			reader.flush(ctx)
		}
	}
	return record.Faces, nil
}

func (reader *scanReader) flush(ctx context.Context) {
	if len(reader.pending) > 0 {
		_ = reader.store.SaveFacesBatch(ctx, reader.pending)
		clear(reader.pending)
		reader.pending = reader.pending[:0]
	}
}

func (reader *scanReader) scan(ctx context.Context, root string, enterDirectory func(string) bool, visit func(fonts.Entry), report func(string, error)) error {
	return fonts.WalkFiles(ctx, root, func(paths []string) {
		reader.prefetch(ctx, paths)
		results := make([]faceLookup, len(paths))
		lookup := func(start int) {
			for index := start; index < len(paths) && ctx.Err() == nil; index += 2 {
				results[index] = reader.lookup(paths[index])
			}
		}
		var workers sync.WaitGroup
		if len(paths) > 1 {
			workers.Go(func() { lookup(1) })
		}
		lookup(0)
		workers.Wait()
		for index, result := range results {
			if ctx.Err() != nil {
				return
			}
			faces, err := reader.read(ctx, result)
			if err != nil {
				report(paths[index], err)
				continue
			}
			for _, face := range faces {
				visit(face)
			}
		}
	}, enterDirectory, report)
}

func systemSources() []string {
	windows := os.Getenv("WINDIR")
	if windows == "" {
		windows = `C:\Windows`
	}
	roots := []string{filepath.Join(windows, "Fonts")}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		roots = append(roots, filepath.Join(local, "Microsoft", "Windows", "Fonts"))
	}
	return roots
}

func (a *appState) refresh() {
	if a.cancelScan != nil {
		a.cancelScan()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancelScan = cancel
	a.scanID++
	current := a.scanID
	a.scanning = true
	a.scanSource, a.scanCount = "", 0
	a.unavailable = make(map[string]bool)
	if a.faceIndex == nil {
		a.faceIndex = make(map[string]int)
		a.familyCounts = make(map[string]int)
	}
	a.dirs = make(map[string][]string)
	a.errors = nil
	a.showErrors = false
	if a.systemIDs == nil {
		a.systemIDs = make(map[string]bool)
	}
	if a.scopeCounts == nil {
		a.scopeCounts = make(map[string]int)
	}
	roots := slices.Clone(a.sources)
	revision := a.charsetRevision
	go func() {
		reader := scanReader{store: a.store}
		var stale store.CacheKeys
		if a.store != nil {
			stale, _ = a.store.CacheKeys(ctx)
		}
		seen := make(map[string]struct{})
		counts := newScopeCounter()
		systemIDs := make(map[string]bool)
		type scanFace struct {
			face   fonts.Entry
			id     string
			system bool
		}
		batch := make([]scanFace, 0, 512)
		var directories []string
		var messages []error
		var source string
		var unavailable []string
		lastFlush := time.Now()
		var lastRebuild time.Time
		flush := func() {
			if len(batch)+len(directories)+len(messages) == 0 || ctx.Err() != nil {
				return
			}
			ready, dirs, errors := batch, directories, messages
			currentSource, found, missing := source, len(seen), unavailable
			unavailable = nil
			totals := maps.Clone(counts.totals)
			done := make(chan struct{})
			a.window.Update(func() {
				defer close(done)
				if current != a.scanID || ctx.Err() != nil {
					return
				}
				a.scanSource, a.scanCount = currentSource, found
				for _, root := range missing {
					a.unavailable[root] = true
				}
				for scope, total := range totals {
					a.scopeCounts[scope] = max(a.scopeCounts[scope], total)
				}
				for _, item := range ready {
					face, id := item.face, item.id
					index, exists := a.faceIndex[id]
					if item.system {
						if exists && !a.systemIDs[id] {
							a.browserReset = true
						}
						a.systemIDs[id] = true
					}
					if exists {
						if !a.faces[index].Equal(face) {
							a.familyCounts[a.faces[index].DisplayName()]--
							a.familyCounts[face.DisplayName()]++
							a.faces[index] = face
							a.browserReset = true
						}
					} else {
						a.familyCounts[face.DisplayName()]++
						a.faceIndex[id] = len(a.faces)
						a.faces = append(a.faces, face)
					}
				}
				for _, path := range dirs {
					parent := filepath.Dir(path)
					if !slices.Contains(a.dirs[parent], path) {
						a.dirs[parent] = append(a.dirs[parent], path)
					}
				}
				a.errors = append(a.errors, errors...)
				if len(ready) > 0 && time.Since(lastRebuild) >= 250*time.Millisecond {
					a.rebuild()
					lastRebuild = time.Now()
				}
			})
			// Keep at most one scan update queued so cached reads cannot flood the UI thread.
			select {
			case <-done:
				batch = batch[:0]
				directories = directories[:0]
				messages = messages[:0]
				lastFlush = time.Now()
			case <-ctx.Done():
			}
		}
		flushIfReady := func() {
			if len(batch)+len(directories)+len(messages) >= cap(batch) || time.Since(lastFlush) >= 100*time.Millisecond {
				flush()
			}
		}
		enqueue := func(face fonts.Entry, system bool) {
			id := face.ID()
			if _, exists := seen[id]; exists {
				return
			}
			seen[id] = struct{}{}
			delete(stale.Files, face.Path)
			if len(stale.Coverage) > 0 {
				delete(stale.Coverage, charsetCacheKey(face, revision))
			}
			counts.add(face, system, roots)
			if system {
				systemIDs[id] = true
			}
			batch = append(batch, scanFace{face: face, id: id, system: system})
			flushIfReady()
		}
		complete := true
		report := func(err error) {
			complete = false
			messages = append(messages, err)
			flushIfReady()
		}
		wanted := make(map[string]map[int]bool)
		if err := fonts.SystemFaces(ctx, func(path string, index int) {
			if wanted[path] == nil {
				wanted[path] = make(map[int]bool)
			}
			wanted[path][index] = true
		}, report); err != nil && ctx.Err() == nil {
			report(localize.Errorf("DirectWrite 系统字体枚举: %v", "DirectWrite system font enumeration: %v", err))
		}
		paths := make([]string, 0, len(wanted))
		for path := range wanted {
			paths = append(paths, path)
		}
		slices.SortFunc(paths, func(left, right string) int { return strings.Compare(strings.ToLower(left), strings.ToLower(right)) })
		for index, path := range paths {
			if ctx.Err() != nil {
				break
			}
			if index%128 == 0 {
				reader.prefetch(ctx, paths[index:min(index+128, len(paths))])
			}
			faces, err := reader.read(ctx, reader.lookup(path))
			if err != nil {
				report(fmt.Errorf("%s: %w", path, err))
				continue
			}
			for _, face := range faces {
				if wanted[path][face.Index] {
					enqueue(face, true)
				}
			}
		}
		flush()
		scannedDirs := make(map[string]bool)
		for _, root := range roots {
			if ctx.Err() != nil {
				break
			}
			source = root
			if info, err := os.Stat(root); err != nil || !info.IsDir() {
				unavailable = append(unavailable, root)
				report(localize.Errorf("文件夹不可访问: %s", "Folder unavailable: %s", root))
				flush()
				continue
			}
			_ = reader.scan(ctx, root, func(path string) bool {
				if path != root {
					directories = append(directories, path)
					flushIfReady()
				}
				if len(roots) > 1 {
					key := scopeKey(path)
					if scannedDirs[key] {
						return false
					}
					scannedDirs[key] = true
				}
				return true
			}, func(face fonts.Entry) {
				enqueue(face, false)
			}, func(path string, err error) {
				report(fmt.Errorf("%s: %w", path, err))
			})
			flush()
		}
		reader.flush(ctx)
		if ctx.Err() == nil && a.store != nil {
			if !complete {
				stale = store.CacheKeys{}
			}
			if err := a.store.Prune(ctx, stale); err != nil && ctx.Err() == nil {
				report(err)
				flush()
			}
		}
		a.window.Update(func() {
			if current == a.scanID {
				if ctx.Err() == nil && len(seen) != len(a.faces) {
					a.browserReset = true
					a.faces = slices.DeleteFunc(a.faces, func(face fonts.Entry) bool {
						_, exists := seen[face.ID()]
						return !exists
					})
					a.faceIndex = make(map[string]int, len(a.faces))
					a.familyCounts = make(map[string]int)
					for index, face := range a.faces {
						a.faceIndex[face.ID()] = index
						a.familyCounts[face.DisplayName()]++
					}
				}
				if ctx.Err() == nil {
					if len(a.systemIDs) != len(systemIDs) {
						a.browserReset = true
					}
					a.systemIDs = systemIDs
					a.scopeCounts = counts.totals
					a.compareIDs = slices.DeleteFunc(a.compareIDs, func(id string) bool {
						_, exists := a.faceIndex[id]
						return !exists
					})
				} else {
					a.recount()
				}
				a.scanning = false
				a.cancelScan = nil
				a.rebuild()
			}
		})
	}()
}
