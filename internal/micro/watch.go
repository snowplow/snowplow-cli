/*
Copyright (c) 2013-present Snowplow Analytics Ltd.
All rights reserved.
This software is made available by Snowplow Analytics, Ltd.,
under the terms of the Snowplow Limited Use License Agreement, Version 1.0
located at https://docs.snowplow.io/limited-use-license-1.0
BY INSTALLING, DOWNLOADING, ACCESSING, USING OR DISTRIBUTING ANY PORTION
OF THE SOFTWARE, YOU AGREE TO THE TERMS OF SUCH LICENSE AGREEMENT.
*/

package micro

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

type stamp struct {
	modTime int64
	size    int64
}

type parser[T any] func(file string) (value T, found bool, err error)

type watched[T any] struct {
	roots        []string
	parse        parser[T]
	stamps       map[string]stamp
	good         map[string]T
	failures     map[string]string
	listings     map[string]map[string]stamp
	scanFailures map[string]string
}

func newWatched[T any](roots []string, parse parser[T]) *watched[T] {
	return &watched[T]{
		roots:        roots,
		parse:        parse,
		stamps:       map[string]stamp{},
		good:         map[string]T{},
		failures:     map[string]string{},
		listings:     map[string]map[string]stamp{},
		scanFailures: map[string]string{},
	}
}

func (w *watched[T]) poll() (bool, []error) {
	current, problems := w.list()
	changed := false
	for _, file := range slices.Sorted(maps.Keys(current)) {
		if previous, read := w.stamps[file]; read && previous == current[file] {
			continue
		}
		value, found, err := w.parse(file)
		_, loaded := w.good[file]
		if err == nil && !found && loaded {
			err = fmt.Errorf("%s: the resourceType is missing or was changed", file)
		}
		if current[file].size == 0 {
			err = fmt.Errorf("%s: the file is empty", file)
		}
		if err != nil {
			delete(w.stamps, file)
			if w.failures[file] != err.Error() {
				w.failures[file] = err.Error()
				problems = append(problems, err)
			}
			continue
		}
		delete(w.failures, file)
		w.stamps[file] = current[file]
		changed = true
		if found {
			w.good[file] = value
		}
	}

	for file := range w.stamps {
		if _, exists := current[file]; !exists {
			delete(w.stamps, file)
			changed = true
		}
	}
	for file := range w.good {
		if _, exists := current[file]; !exists {
			delete(w.good, file)
			changed = true
		}
	}
	maps.DeleteFunc(w.failures, func(file string, _ string) bool {
		_, exists := current[file]
		return !exists
	})

	return changed, problems
}

func (w *watched[T]) forget() {
	clear(w.stamps)
}

func (w *watched[T]) files() []string {
	return slices.Sorted(maps.Keys(w.good))
}

func (w *watched[T]) list() (map[string]stamp, []error) {
	current := map[string]stamp{}
	var problems []error
	for _, root := range w.roots {
		listing, err := scan(root)
		if err != nil {
			if w.scanFailures[root] != err.Error() {
				w.scanFailures[root] = err.Error()
				problems = append(problems, err)
			}
			listing = w.listings[root]
		} else {
			delete(w.scanFailures, root)
			w.listings[root] = listing
		}
		maps.Copy(current, listing)
	}
	return current, problems
}

func scan(root string) (map[string]stamp, error) {
	stamps := map[string]stamp{}
	resolved, err := filepath.EvalSymlinks(root)
	if errors.Is(err, fs.ErrNotExist) {
		return stamps, nil
	}
	if err != nil {
		return nil, err
	}

	err = filepath.WalkDir(resolved, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if entry.IsDir() || !isResourceFile(path) {
			return nil
		}
		info, err := os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		inRoot, err := filepath.Rel(resolved, path)
		if err != nil {
			return err
		}
		stamps[filepath.Join(root, inRoot)] = stamp{modTime: info.ModTime().UnixNano(), size: info.Size()}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return stamps, nil
}

func isResourceFile(path string) bool {
	return slices.Contains([]string{".yaml", ".yml", ".json"}, filepath.Ext(path))
}
