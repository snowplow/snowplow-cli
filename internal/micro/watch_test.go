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
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func writeFile(t *testing.T, path string, body string) {
	t.Helper()
	err := os.MkdirAll(filepath.Dir(path), 0755)
	if err != nil {
		t.Fatal(err)
	}
	err = os.WriteFile(path, []byte(body), 0644)
	if err != nil {
		t.Fatal(err)
	}
}

func textParser(file string) (string, bool, error) {
	body, err := os.ReadFile(file)
	if err != nil {
		return "", false, err
	}
	text := string(body)
	if strings.HasPrefix(text, "broken") {
		return "", false, fmt.Errorf("%s: broken", filepath.Base(file))
	}
	if strings.HasPrefix(text, "other") {
		return "", false, nil
	}
	return text, true, nil
}

func TestPoll_LoadsNewAndChangedFiles(t *testing.T) {
	dir := t.TempDir()
	w := newWatched([]string{dir}, textParser)

	changed, problems := w.poll()
	if changed || len(problems) != 0 {
		t.Fatalf("empty folder: changed=%v problems=%v", changed, problems)
	}

	file := filepath.Join(dir, "vendor", "a.yaml")
	writeFile(t, file, "one")
	changed, problems = w.poll()
	if !changed || len(problems) != 0 {
		t.Fatalf("new file: changed=%v problems=%v", changed, problems)
	}
	if diff := cmp.Diff(map[string]string{file: "one"}, w.good); diff != "" {
		t.Fatal(diff)
	}

	changed, _ = w.poll()
	if changed {
		t.Fatal("nothing was written, but poll reported a change")
	}

	writeFile(t, file, "one more")
	changed, _ = w.poll()
	if !changed || w.good[file] != "one more" {
		t.Fatalf("edited file: changed=%v good=%v", changed, w.good)
	}
}

func TestPoll_KeepsLastGoodVersionOfBrokenFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.yaml")
	other := filepath.Join(dir, "b.yaml")
	writeFile(t, file, "one")
	writeFile(t, other, "two")
	w := newWatched([]string{dir}, textParser)
	w.poll()

	writeFile(t, file, "broken now")
	changed, problems := w.poll()
	if changed {
		t.Fatal("a file that failed to load was reported as a change")
	}
	if len(problems) != 1 || problems[0].Error() != "a.yaml: broken" {
		t.Fatalf("problems=%v", problems)
	}
	if diff := cmp.Diff(map[string]string{file: "one", other: "two"}, w.good); diff != "" {
		t.Fatal(diff)
	}

	_, problems = w.poll()
	if len(problems) != 0 {
		t.Fatalf("an unchanged broken file was reported again: %v", problems)
	}
}

func TestPoll_DropsRemovedFiles(t *testing.T) {
	dir := t.TempDir()
	removed := filepath.Join(dir, "removed.yaml")
	kept := filepath.Join(dir, "kept.yml")
	writeFile(t, removed, "one")
	writeFile(t, kept, "three")
	w := newWatched([]string{dir}, textParser)
	w.poll()

	err := os.Remove(removed)
	if err != nil {
		t.Fatal(err)
	}
	changed, problems := w.poll()
	if !changed || len(problems) != 0 {
		t.Fatalf("changed=%v problems=%v", changed, problems)
	}
	if diff := cmp.Diff([]string{kept}, w.files()); diff != "" {
		t.Fatal(diff)
	}
}

func TestPoll_KeepsLastGoodVersionOfFileThatStopsMatching(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "retyped.json")
	writeFile(t, file, "two")
	w := newWatched([]string{dir}, textParser)
	w.poll()

	writeFile(t, file, "other resource")
	changed, problems := w.poll()
	if changed {
		t.Fatal("a file that stopped matching was reported as a change")
	}
	if len(problems) != 1 || !strings.Contains(problems[0].Error(), file) || !strings.Contains(problems[0].Error(), "resourceType") {
		t.Fatalf("problems=%v", problems)
	}
	if diff := cmp.Diff(map[string]string{file: "two"}, w.good); diff != "" {
		t.Fatal(diff)
	}

	writeFile(t, file, "two again")
	changed, problems = w.poll()
	if !changed || len(problems) != 0 {
		t.Fatalf("fixed file: changed=%v problems=%v", changed, problems)
	}
	if diff := cmp.Diff(map[string]string{file: "two again"}, w.good); diff != "" {
		t.Fatal(diff)
	}
}

func TestPoll_SkipsFilesThatNeverMatched(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "package.json"), "other resource")
	w := newWatched([]string{dir}, textParser)

	_, problems := w.poll()
	if len(problems) != 0 || len(w.good) != 0 {
		t.Fatalf("problems=%v good=%v", problems, w.good)
	}
}

func TestPoll_IgnoresMissingFoldersAndOtherFileTypes(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "notes.txt"), "one")
	writeFile(t, filepath.Join(dir, "image.png"), "two")
	w := newWatched([]string{filepath.Join(dir, "missing"), dir}, textParser)

	changed, problems := w.poll()
	if changed || len(problems) != 0 || len(w.good) != 0 {
		t.Fatalf("changed=%v problems=%v good=%v", changed, problems, w.good)
	}
}

func TestPoll_ReportsUnreadableFolderOnce(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read every folder")
	}
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked")
	file := filepath.Join(locked, "a.yaml")
	writeFile(t, file, "one")
	w := newWatched([]string{dir}, textParser)
	w.poll()

	err := os.Chmod(locked, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0755) })

	changed, problems := w.poll()
	if changed || len(problems) != 1 {
		t.Fatalf("first poll: changed=%v problems=%v", changed, problems)
	}
	changed, problems = w.poll()
	if changed || len(problems) != 0 {
		t.Fatalf("second poll: changed=%v problems=%v", changed, problems)
	}
	if w.good[file] != "one" {
		t.Fatalf("the loaded file was dropped: %v", w.good)
	}

	err = os.Chmod(locked, 0755)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, file, "one more")
	changed, problems = w.poll()
	if !changed || len(problems) != 0 || w.good[file] != "one more" {
		t.Fatalf("after fix: changed=%v problems=%v good=%v", changed, problems, w.good)
	}
	err = os.Chmod(locked, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, problems = w.poll()
	if len(problems) != 1 {
		t.Fatalf("a new failure after a good poll was not reported: %v", problems)
	}
}

func TestPoll_KeepsLastGoodVersionOfEmptiedFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.yaml")
	writeFile(t, file, "one")
	w := newWatched([]string{dir}, textParser)
	w.poll()

	writeFile(t, file, "")
	added := filepath.Join(dir, "b.yaml")
	writeFile(t, added, "two")
	changed, problems := w.poll()

	if !changed || len(problems) != 1 || !strings.Contains(problems[0].Error(), "a.yaml: the file is empty") {
		t.Fatalf("changed=%v problems=%v", changed, problems)
	}
	if diff := cmp.Diff(map[string]string{file: "one", added: "two"}, w.good); diff != "" {
		t.Fatal(diff)
	}
}

func TestPoll_RetriesFileThatCouldNotBeRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read every file")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "a.yaml")
	writeFile(t, file, "one")
	err := os.Chmod(file, 0)
	if err != nil {
		t.Fatal(err)
	}
	w := newWatched([]string{dir}, textParser)

	changed, problems := w.poll()
	if changed || len(problems) != 1 {
		t.Fatalf("unreadable file: changed=%v problems=%v", changed, problems)
	}
	changed, problems = w.poll()
	if changed || len(problems) != 0 {
		t.Fatalf("the same failure was reported twice: changed=%v problems=%v", changed, problems)
	}

	err = os.Chmod(file, 0644)
	if err != nil {
		t.Fatal(err)
	}
	changed, problems = w.poll()
	if !changed || len(problems) != 0 || w.good[file] != "one" {
		t.Fatalf("readable again: changed=%v problems=%v good=%v", changed, problems, w.good)
	}
}

func TestPoll_FollowsSymlinkedFiles(t *testing.T) {
	target := filepath.Join(t.TempDir(), "target.yaml")
	writeFile(t, target, "one")
	dir := t.TempDir()
	link := filepath.Join(dir, "a.yaml")
	err := os.Symlink(target, link)
	if err != nil {
		t.Skip("symlinks are not available here")
	}
	err = os.Symlink(t.TempDir(), filepath.Join(dir, "folder.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	err = os.Symlink(filepath.Join(dir, "missing"), filepath.Join(dir, "dangling.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	w := newWatched([]string{dir}, textParser)

	changed, problems := w.poll()
	if !changed || len(problems) != 0 {
		t.Fatalf("first poll: changed=%v problems=%v", changed, problems)
	}
	if diff := cmp.Diff(map[string]string{link: "one"}, w.good); diff != "" {
		t.Fatal(diff)
	}

	writeFile(t, target, "one more")
	changed, problems = w.poll()
	if !changed || len(problems) != 0 || w.good[link] != "one more" {
		t.Fatalf("edited target: changed=%v problems=%v good=%v", changed, problems, w.good)
	}
}

func TestPoll_FollowsSymlinkedFolder(t *testing.T) {
	target := t.TempDir()
	writeFile(t, filepath.Join(target, "vendor", "a.yaml"), "one")
	link := filepath.Join(t.TempDir(), "schemas")
	err := os.Symlink(target, link)
	if err != nil {
		t.Skip("symlinks are not available here")
	}
	w := newWatched([]string{link}, textParser)

	changed, problems := w.poll()

	if !changed || len(problems) != 0 {
		t.Fatalf("changed=%v problems=%v", changed, problems)
	}
	if diff := cmp.Diff(map[string]string{filepath.Join(link, "vendor", "a.yaml"): "one"}, w.good); diff != "" {
		t.Fatal(diff)
	}
}

func TestPoll_KeepsOtherFoldersUpToDateWhenOneCannotBeRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read every folder")
	}
	locked := t.TempDir()
	healthy := t.TempDir()
	lockedFile := filepath.Join(locked, "a.yaml")
	healthyFile := filepath.Join(healthy, "b.yaml")
	writeFile(t, lockedFile, "one")
	writeFile(t, healthyFile, "two")
	w := newWatched([]string{locked, healthy}, textParser)
	w.poll()

	err := os.Chmod(locked, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0755) })
	writeFile(t, healthyFile, "two more")
	changed, problems := w.poll()

	if !changed || len(problems) != 1 {
		t.Fatalf("changed=%v problems=%v", changed, problems)
	}
	if diff := cmp.Diff(map[string]string{lockedFile: "one", healthyFile: "two more"}, w.good); diff != "" {
		t.Fatal(diff)
	}
}
