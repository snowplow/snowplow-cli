/*
Copyright (c) 2013-present Snowplow Analytics Ltd.
All rights reserved.
This software is made available by Snowplow Analytics, Ltd.,
under the terms of the Snowplow Limited Use License Agreement, Version 1.0
located at https://docs.snowplow.io/limited-use-license-1.0
BY INSTALLING, DOWNLOADING, ACCESSING, USING OR DISTRIBUTING ANY PORTION
OF THE SOFTWARE, YOU AGREE TO THE TERMS OF SUCH LICENSE AGREEMENT.
*/

package util

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"github.com/snowplow/snowplow-cli/internal/model"
	"gopkg.in/yaml.v3"
	kjson "k8s.io/apimachinery/pkg/util/json"
)

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s failed: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func MaybeResourcesAtMergeBase(ctx context.Context, dir string, ref string, searchPaths []string) (map[string]map[string]any, error) {
	files := map[string]map[string]any{}

	if strings.HasPrefix(ref, "-") {
		return nil, fmt.Errorf("invalid git ref %s", ref)
	}

	out, err := runGit(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}
	topLevel, err := filepath.EvalSymlinks(strings.TrimSpace(out))
	if err != nil {
		return nil, err
	}

	out, err = runGit(ctx, dir, "merge-base", "HEAD", ref)
	if err != nil {
		return nil, fmt.Errorf("could not find where the branch started from %s: fetch the full history (for example actions/checkout with fetch-depth: 0) and make sure %s is fetched: %w", ref, ref, err)
	}
	mergeBase := strings.TrimSpace(out)

	for _, searchPath := range searchPaths {
		relPath, err := evalSymlinksRelativeToRepo(topLevel, searchPath)
		if err != nil {
			return nil, err
		}
		found, err := gitListAndShowResourcesAtMergeBase(ctx, topLevel, mergeBase, relPath)
		if err != nil {
			return nil, err
		}
		maps.Copy(files, found)
	}

	_, problems := ResolveDataStructureRefs(files, dataStructureReaderAtMergeBase(ctx, topLevel, mergeBase))
	err = problems.Err()
	if err != nil {
		return nil, fmt.Errorf("could not resolve data structure references at %s, where the branch started from %s: %w", mergeBase, ref, err)
	}

	return files, nil
}

func dataStructureReaderAtMergeBase(ctx context.Context, topLevel string, mergeBase string) DataStructureReader {
	return func(file string) (*model.DataStructure, error) {
		relPath, err := filepath.Rel(topLevel, file)
		if err != nil {
			return nil, err
		}
		if relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("path %s is outside the git repository %s", file, topLevel)
		}
		gitPath := filepath.ToSlash(relPath)

		blobPath, found, err := blobPathAtMergeBase(ctx, topLevel, mergeBase, gitPath)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, fmt.Errorf("%s at %s: %w", gitPath, mergeBase, fs.ErrNotExist)
		}

		body, err := runGit(ctx, topLevel, "show", fmt.Sprintf("%s:%s", mergeBase, blobPath))
		if err != nil {
			return nil, err
		}
		return parseDataStructure(filepath.Ext(gitPath), []byte(body))
	}
}

func blobPathAtMergeBase(ctx context.Context, topLevel string, mergeBase string, gitPath string) (string, bool, error) {
	mode, objectType, listed, err := lsTreeEntryAtMergeBase(ctx, topLevel, mergeBase, gitPath)
	if err != nil {
		return "", false, err
	}
	if listed && mode != "120000" {
		return gitPath, objectType == "blob", nil
	}
	return followLinksAtMergeBase(ctx, topLevel, mergeBase, gitPath)
}

func lsTreeEntryAtMergeBase(ctx context.Context, topLevel string, mergeBase string, gitPath string) (string, string, bool, error) {
	out, err := runGit(ctx, topLevel, "ls-tree", "-z", mergeBase, "--", gitPath)
	if err != nil {
		return "", "", false, err
	}
	mode, objectType, _, listed := parseLsTreeEntry(strings.TrimSuffix(out, "\x00"))
	return mode, objectType, listed, nil
}

func followLinksAtMergeBase(ctx context.Context, topLevel string, mergeBase string, gitPath string) (string, bool, error) {
	pending := strings.Split(gitPath, "/")
	resolved := ""
	objectType := "tree"
	for links := 0; len(pending) > 0; {
		if objectType != "tree" {
			return "", false, nil
		}
		candidate := path.Join(resolved, pending[0])
		pending = pending[1:]
		mode, entryType, listed, err := lsTreeEntryAtMergeBase(ctx, topLevel, mergeBase, candidate)
		if err != nil {
			return "", false, err
		}
		if !listed {
			return "", false, nil
		}
		if mode != "120000" {
			resolved, objectType = candidate, entryType
			continue
		}

		links++
		if links > 5 {
			return "", false, nil
		}
		target, err := runGit(ctx, topLevel, "show", fmt.Sprintf("%s:%s", mergeBase, candidate))
		if err != nil {
			return "", false, err
		}
		if path.IsAbs(target) {
			return "", false, nil
		}
		next := path.Clean(path.Join(path.Dir(candidate), target))
		if next == ".." || strings.HasPrefix(next, "../") {
			return "", false, nil
		}
		if next != "." {
			pending = append(strings.Split(next, "/"), pending...)
		}
		resolved, objectType = "", "tree"
	}
	return resolved, objectType == "blob", nil
}

func evalSymlinksRelativeToRepo(topLevel string, searchPath string) (string, error) {
	absPath, err := filepath.Abs(searchPath)
	if err != nil {
		return "", err
	}
	realPath, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		return "", err
	}
	relPath, err := filepath.Rel(topLevel, realPath)
	if err != nil {
		return "", err
	}
	if relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %s is outside the git repository %s", searchPath, topLevel)
	}
	return relPath, nil
}

func gitListAndShowResourcesAtMergeBase(ctx context.Context, topLevel string, mergeBase string, relPath string) (map[string]map[string]any, error) {
	files := map[string]map[string]any{}

	listed, err := runGit(ctx, topLevel, "ls-tree", "-r", "-z", mergeBase, "--", filepath.ToSlash(relPath))
	if err != nil {
		return nil, err
	}

	for entry := range strings.SplitSeq(listed, "\x00") {
		mode, _, gitPath, ok := parseLsTreeEntry(entry)
		if !ok {
			continue
		}
		ext := filepath.Ext(gitPath)
		if !isResourceExtension(ext) {
			continue
		}

		blobPath := gitPath
		if mode == "120000" {
			resolved, found, err := resolveLinkAtMergeBase(ctx, topLevel, mergeBase, gitPath)
			if err != nil {
				return nil, err
			}
			if !found {
				slog.Debug("validation", "msg", "skipping symbolic link at base, its target is outside the repository, missing or loops", "file", gitPath, "base", mergeBase)
				continue
			}
			blobPath = resolved
		}

		body, err := runGit(ctx, topLevel, "show", fmt.Sprintf("%s:%s", mergeBase, blobPath))
		if err != nil {
			return nil, err
		}
		ds, err := unmarshalResource(ext, body)
		if err != nil {
			return nil, fmt.Errorf("failed to read %s at %s: %w", gitPath, mergeBase, err)
		}

		files[filepath.Join(topLevel, filepath.FromSlash(gitPath))] = ds
	}

	return files, nil
}

func isResourceExtension(ext string) bool {
	return ext == ".json" || ext == ".yaml" || ext == ".yml"
}

func unmarshalResource(ext string, body string) (map[string]any, error) {
	ds := map[string]any{}
	var err error
	switch ext {
	case ".json":
		err = kjson.Unmarshal([]byte(body), &ds)
	case ".yaml", ".yml":
		err = yaml.Unmarshal([]byte(body), &ds)
	}
	return ds, err
}

func parseLsTreeEntry(entry string) (string, string, string, bool) {
	meta, gitPath, found := strings.Cut(entry, "\t")
	if !found {
		return "", "", "", false
	}
	fields := strings.Fields(meta)
	if len(fields) != 3 {
		return "", "", "", false
	}
	return fields[0], fields[1], gitPath, true
}

func resolveLinkAtMergeBase(ctx context.Context, topLevel string, mergeBase string, linkPath string) (string, bool, error) {
	current := linkPath
	for range 5 {
		target, err := runGit(ctx, topLevel, "show", fmt.Sprintf("%s:%s", mergeBase, current))
		if err != nil {
			return "", false, err
		}
		if path.IsAbs(target) {
			return "", false, nil
		}
		next := path.Clean(path.Join(path.Dir(current), target))
		if next == ".." || strings.HasPrefix(next, "../") {
			return "", false, nil
		}

		listed, err := runGit(ctx, topLevel, "ls-tree", "-z", mergeBase, "--", next)
		if err != nil {
			return "", false, err
		}
		mode, objectType, listedPath, ok := parseLsTreeEntry(strings.TrimSuffix(listed, "\x00"))
		if !ok || listedPath != next {
			return "", false, nil
		}
		if mode == "120000" {
			current = next
			continue
		}
		if objectType != "blob" {
			return "", false, nil
		}
		return next, true, nil
	}
	return "", false, nil
}
