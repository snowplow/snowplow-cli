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
	roots     []string
	parse     parser[T]
	stamps    map[string]stamp
	good      map[string]T
	failures  map[string]string
	scanError string
}

func newWatched[T any](roots []string, parse parser[T]) *watched[T] {
	return &watched[T]{roots: roots, parse: parse, stamps: map[string]stamp{}, good: map[string]T{}, failures: map[string]string{}}
}

func (w *watched[T]) poll() (bool, []error) {
	current, err := scan(w.roots)
	if err != nil {
		if err.Error() == w.scanError {
			return false, nil
		}
		w.scanError = err.Error()
		return false, []error{err}
	}
	w.scanError = ""

	changed := false
	var problems []error
	for _, file := range slices.Sorted(maps.Keys(current)) {
		if previous, read := w.stamps[file]; read && previous == current[file] {
			continue
		}
		value, found, err := w.parse(file)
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
		} else {
			delete(w.good, file)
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

func (w *watched[T]) files() []string {
	return slices.Sorted(maps.Keys(w.good))
}

func scan(roots []string) (map[string]stamp, error) {
	stamps := map[string]stamp{}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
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
			stamps[path] = stamp{modTime: info.ModTime().UnixNano(), size: info.Size()}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return stamps, nil
}

func isResourceFile(path string) bool {
	return slices.Contains([]string{".yaml", ".yml", ".json"}, filepath.Ext(path))
}
