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
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func isolateGitInTest(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
}

func gitInTest(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "user.email=test@example.com", "-c", "user.name=test", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}

func writeInTest(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func Test_MaybeResourcesAtMergeBase(t *testing.T) {
	isolateGitInTest(t)
	repo := t.TempDir()
	gitInTest(t, repo, "init", "-q", "-b", "main")
	dpFile := filepath.Join(repo, "tracking", "dp.yaml")
	writeInTest(t, dpFile, "resourceType: data-product\ndata:\n  name: at base\n")
	gitInTest(t, repo, "add", ".")
	gitInTest(t, repo, "commit", "-q", "-m", "base")
	gitInTest(t, repo, "checkout", "-q", "-b", "feature")

	gitInTest(t, repo, "checkout", "-q", "main")
	writeInTest(t, dpFile, "resourceType: data-product\ndata:\n  name: on main tip\n")
	gitInTest(t, repo, "commit", "-q", "-am", "main moves on")
	gitInTest(t, repo, "checkout", "-q", "feature")

	writeInTest(t, dpFile, "resourceType: data-product\ndata:\n  name: local\n")
	writeInTest(t, filepath.Join(repo, "tracking", "new.json"), `{"resourceType": "data-product"}`)
	gitInTest(t, repo, "add", ".")
	gitInTest(t, repo, "commit", "-q", "-m", "feature work")

	t.Chdir(filepath.Join(repo, "tracking"))
	res, err := MaybeResourcesAtMergeBase(context.Background(), ".", "main", []string{"."})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	realRepo, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	baseDpFile := filepath.Join(realRepo, "tracking", "dp.yaml")
	data, _ := res[baseDpFile]["data"].(map[string]any)
	if data["name"] != "at base" {
		t.Errorf("expected the file at the merge base, got: %v", res)
	}
	if len(res) != 1 {
		t.Errorf("a file absent at base should be left out, got: %v", res)
	}
}

func Test_MaybeResourcesAtMergeBase_InvalidRef(t *testing.T) {
	isolateGitInTest(t)
	repo := t.TempDir()
	gitInTest(t, repo, "init", "-q", "-b", "main")
	writeInTest(t, filepath.Join(repo, "dp.yaml"), "resourceType: data-product\n")
	gitInTest(t, repo, "add", ".")
	gitInTest(t, repo, "commit", "-q", "-m", "base")

	for _, ref := range []string{"origin/does-not-exist", "--all"} {
		_, err := MaybeResourcesAtMergeBase(context.Background(), repo, ref, []string{repo})
		if err == nil {
			t.Errorf("expected an error for ref %s", ref)
		}
	}

	_, err := MaybeResourcesAtMergeBase(context.Background(), repo, "origin/does-not-exist", []string{repo})
	if err == nil || !strings.Contains(err.Error(), "fetch-depth: 0") {
		t.Errorf("expected an actionable error for an unknown ref, got: %v", err)
	}
}

func Test_MaybeResourcesAtMergeBase_MissingGit(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	_, err := MaybeResourcesAtMergeBase(context.Background(), t.TempDir(), "main", []string{"."})
	if err == nil || !strings.Contains(err.Error(), "executable file not found") {
		t.Errorf("expected the missing git binary in the error, got: %v", err)
	}
}

func Test_MaybeResourcesAtMergeBase_NotARepo(t *testing.T) {
	isolateGitInTest(t)
	dir := t.TempDir()
	writeInTest(t, filepath.Join(dir, "dp.yaml"), "resourceType: data-product\n")
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))

	_, err := MaybeResourcesAtMergeBase(context.Background(), dir, "main", []string{dir})
	if err == nil {
		t.Error("expected an error outside a git repository")
	}
}

func Test_MaybeResourcesAtMergeBase_ShallowClone(t *testing.T) {
	isolateGitInTest(t)
	origin := t.TempDir()
	gitInTest(t, origin, "init", "-q", "-b", "main")
	writeInTest(t, filepath.Join(origin, "dp.yaml"), "resourceType: data-product\n")
	gitInTest(t, origin, "add", ".")
	gitInTest(t, origin, "commit", "-q", "-m", "base")
	gitInTest(t, origin, "checkout", "-q", "-b", "feature")
	writeInTest(t, filepath.Join(origin, "dp.yaml"), "resourceType: data-product\ndata: {name: feature}\n")
	gitInTest(t, origin, "commit", "-q", "-am", "feature")
	gitInTest(t, origin, "checkout", "-q", "main")
	writeInTest(t, filepath.Join(origin, "other.yaml"), "resourceType: data-product\n")
	gitInTest(t, origin, "add", ".")
	gitInTest(t, origin, "commit", "-q", "-m", "main moves on")

	parent := t.TempDir()
	gitInTest(t, parent, "clone", "-q", "--depth", "1", "--no-single-branch", "--branch", "feature", "file://"+origin, "clone")
	clone := filepath.Join(parent, "clone")

	_, err := MaybeResourcesAtMergeBase(context.Background(), clone, "origin/main", []string{clone})
	if err == nil {
		t.Fatal("expected an error when the merge base is not in a shallow clone")
	}
	want := "could not find where the branch started from origin/main: fetch the full history (for example actions/checkout with fetch-depth: 0) and make sure origin/main is fetched"
	if !strings.Contains(err.Error(), want) {
		t.Errorf("expected an actionable error, got: %v", err)
	}
	if !strings.Contains(err.Error(), "git merge-base HEAD origin/main failed") {
		t.Errorf("expected the git error to stay wrapped, got: %v", err)
	}
}

func Test_MaybeResourcesAtMergeBase_DotDotPrefixedDirectory(t *testing.T) {
	isolateGitInTest(t)
	repo := t.TempDir()
	gitInTest(t, repo, "init", "-q", "-b", "main")
	writeInTest(t, filepath.Join(repo, "..config", "dp.yaml"), "resourceType: data-product\ndata: {name: at base}\n")
	gitInTest(t, repo, "add", ".")
	gitInTest(t, repo, "commit", "-q", "-m", "base")

	res, err := MaybeResourcesAtMergeBase(context.Background(), repo, "main", []string{filepath.Join(repo, "..config")})
	if err != nil {
		t.Fatalf("a directory named ..config inside the repo should be accepted, got: %v", err)
	}
	if len(res) != 1 {
		t.Errorf("expected the file under ..config, got: %v", res)
	}

	_, err = MaybeResourcesAtMergeBase(context.Background(), repo, "main", []string{filepath.Dir(repo)})
	if err == nil || !strings.Contains(err.Error(), "outside the git repository") {
		t.Errorf("expected a path outside the repository to be rejected, got: %v", err)
	}
}

func Test_MaybeResourcesAtMergeBase_SymbolicLinks(t *testing.T) {
	isolateGitInTest(t)
	repo := t.TempDir()
	writeInTest(t, filepath.Join(repo, "shared", "dp.yaml"), "resourceType: data-product\ndata: {name: behind link}\n")
	writeInTest(t, filepath.Join(repo, "tracking", "plain.yaml"), "resourceType: data-product\ndata: {name: plain}\n")
	links := map[string]string{
		"linked.yaml":   filepath.Join("..", "shared", "dp.yaml"),
		"chained.yaml":  "linked.yaml",
		"outside.yaml":  filepath.Join("..", "..", "outside.yaml"),
		"absolute.yaml": "/etc/hosts.yaml",
		"missing.yaml":  "nowhere.yaml",
		"loop-a.yaml":   "loop-b.yaml",
		"loop-b.yaml":   "loop-a.yaml",
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(repo, "tracking", name)); err != nil {
			t.Fatal(err)
		}
	}
	gitInTest(t, repo, "init", "-q", "-b", "main")
	gitInTest(t, repo, "add", ".")
	gitInTest(t, repo, "commit", "-q", "-m", "base")

	res, err := MaybeResourcesAtMergeBase(context.Background(), repo, "main", []string{filepath.Join(repo, "tracking")})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	realRepo, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for f, r := range res {
		rel, _ := filepath.Rel(filepath.Join(realRepo, "tracking"), f)
		data, _ := r["data"].(map[string]any)
		name, _ := data["name"].(string)
		names[rel] = name
	}
	want := map[string]string{"plain.yaml": "plain", "linked.yaml": "behind link", "chained.yaml": "behind link"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("got %v, want %v", names, want)
	}
}

func Test_MaybeResourcesAtMergeBase_SeveralPathsAndOtherFiles(t *testing.T) {
	isolateGitInTest(t)
	repo := t.TempDir()
	gitInTest(t, repo, "init", "-q", "-b", "main")
	writeInTest(t, filepath.Join(repo, "one", "README.md"), "not a resource\n")
	writeInTest(t, filepath.Join(repo, "one", "dp.yaml"), "resourceType: data-product\n")
	writeInTest(t, filepath.Join(repo, "two", "sa.json"), `{"resourceType": "source-application"}`)
	writeInTest(t, filepath.Join(repo, "three", "ignored.yaml"), "resourceType: data-product\n")
	gitInTest(t, repo, "add", ".")
	gitInTest(t, repo, "commit", "-q", "-m", "base")

	res, err := MaybeResourcesAtMergeBase(context.Background(), repo, "main", []string{filepath.Join(repo, "one"), filepath.Join(repo, "two")})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	realRepo, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]any{
		filepath.Join(realRepo, "one", "dp.yaml"): {"resourceType": "data-product"},
		filepath.Join(realRepo, "two", "sa.json"): {"resourceType": "source-application"},
	}
	if !reflect.DeepEqual(res, want) {
		t.Errorf("got %v, want %v", res, want)
	}
}

func Test_MaybeResourcesAtMergeBase_ReadsEveryResourceExtension(t *testing.T) {
	isolateGitInTest(t)
	repo := t.TempDir()
	gitInTest(t, repo, "init", "-q", "-b", "main")
	writeInTest(t, filepath.Join(repo, "a.json"), `{"resourceType": "source-application"}`)
	writeInTest(t, filepath.Join(repo, "b.yaml"), "resourceType: data-product\n")
	writeInTest(t, filepath.Join(repo, "c.yml"), "resourceType: data-product\n")
	gitInTest(t, repo, "add", ".")
	gitInTest(t, repo, "commit", "-q", "-m", "base")

	res, err := MaybeResourcesAtMergeBase(context.Background(), repo, "main", []string{repo})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	realRepo, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]any{
		filepath.Join(realRepo, "a.json"): {"resourceType": "source-application"},
		filepath.Join(realRepo, "b.yaml"): {"resourceType": "data-product"},
		filepath.Join(realRepo, "c.yml"):  {"resourceType": "data-product"},
	}
	if !reflect.DeepEqual(res, want) {
		t.Errorf("got %v, want %v", res, want)
	}
}

func Test_MaybeResourcesAtMergeBase_UnreadableFile(t *testing.T) {
	isolateGitInTest(t)
	repo := t.TempDir()
	gitInTest(t, repo, "init", "-q", "-b", "main")
	writeInTest(t, filepath.Join(repo, "tracking", "broken.json"), "{not json")
	gitInTest(t, repo, "add", ".")
	gitInTest(t, repo, "commit", "-q", "-m", "base")

	res, err := MaybeResourcesAtMergeBase(context.Background(), repo, "main", []string{filepath.Join(repo, "tracking")})
	if err == nil || !strings.Contains(err.Error(), "failed to read tracking/broken.json at ") {
		t.Errorf("expected the broken file to be named in the error, got: %v", err)
	}
	if res != nil {
		t.Errorf("expected no resources next to an error, got: %v", res)
	}
}

const dataProductWithRefAtBaseInTest = `resourceType: data-product
data:
  eventSpecifications:
    - event:
        source:
          $ref: %s
`

func Test_MaybeResourcesAtMergeBase_ResolvesDataStructureRefsAtBase(t *testing.T) {
	isolateGitInTest(t)
	repo := t.TempDir()
	gitInTest(t, repo, "init", "-q", "-b", "main")
	dsFile := filepath.Join(repo, "data-structures", "com.acme", "click.yaml")
	writeInTest(t, dsFile, dataStructureInTest("event", "click", "1-0-0"))
	writeInTest(t, filepath.Join(repo, "data-structures", "com.acme", "view.json"), strings.Replace(productDataStructureJsonInTest, `"entity"`, `"event"`, 1))
	if err := os.Symlink("click.yaml", filepath.Join(repo, "data-structures", "com.acme", "linked.yaml")); err != nil {
		t.Fatal(err)
	}
	writeInTest(t, filepath.Join(repo, "tracking", "plain.yaml"), fmt.Sprintf(dataProductWithRefAtBaseInTest, "../data-structures/com.acme/click.yaml"))
	writeInTest(t, filepath.Join(repo, "tracking", "json.yaml"), fmt.Sprintf(dataProductWithRefAtBaseInTest, "../data-structures/com.acme/view.json"))
	writeInTest(t, filepath.Join(repo, "tracking", "linked.yaml"), fmt.Sprintf(dataProductWithRefAtBaseInTest, "../data-structures/com.acme/linked.yaml"))
	writeInTest(t, filepath.Join(repo, "..shared", "user.yaml"), dataStructureInTest("event", "user", "3-0-0"))
	writeInTest(t, filepath.Join(repo, "tracking", "dotdot.yaml"), fmt.Sprintf(dataProductWithRefAtBaseInTest, "../..shared/user.yaml"))
	links := map[string]string{
		"folder-link": "data-structures",
		"deep/chain":  filepath.Join("..", "folder-link", "com.acme"),
		"root-link":   ".",
		"five-1":      "five-2",
		"five-2":      "five-3",
		"five-3":      "five-4",
		"five-4":      "five-5",
		"five-5":      "data-structures",
	}
	if err := os.MkdirAll(filepath.Join(repo, "deep"), 0755); err != nil {
		t.Fatal(err)
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(repo, name)); err != nil {
			t.Fatal(err)
		}
	}
	writeInTest(t, filepath.Join(repo, "tracking", "folder.yaml"), fmt.Sprintf(dataProductWithRefAtBaseInTest, "../folder-link/com.acme/click.yaml"))
	writeInTest(t, filepath.Join(repo, "tracking", "chain.yaml"), fmt.Sprintf(dataProductWithRefAtBaseInTest, "../deep/chain/linked.yaml"))
	writeInTest(t, filepath.Join(repo, "tracking", "five.yaml"), fmt.Sprintf(dataProductWithRefAtBaseInTest, "../five-1/com.acme/click.yaml"))
	writeInTest(t, filepath.Join(repo, "tracking", "root.yaml"), fmt.Sprintf(dataProductWithRefAtBaseInTest, "../root-link/data-structures/com.acme/view.json"))
	gitInTest(t, repo, "add", ".")
	gitInTest(t, repo, "commit", "-q", "-m", "base")
	gitInTest(t, repo, "checkout", "-q", "-b", "feature")
	writeInTest(t, dsFile, dataStructureInTest("event", "click", "1-0-1"))
	gitInTest(t, repo, "commit", "-q", "-am", "bump the data structure")

	res, err := MaybeResourcesAtMergeBase(context.Background(), repo, "main", []string{filepath.Join(repo, "tracking")})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	realRepo, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]any{}
	for _, name := range []string{"plain.yaml", "json.yaml", "linked.yaml", "dotdot.yaml", "folder.yaml", "chain.yaml", "root.yaml", "five.yaml"} {
		got[name] = sourceAtInTest(t, res[filepath.Join(realRepo, "tracking", name)], "data", "eventSpecifications", 0, "event")
	}
	want := map[string]any{
		"plain.yaml":  "iglu:com.acme/click/jsonschema/1-0-0",
		"json.yaml":   "iglu:com.acme/product/jsonschema/2-0-0",
		"linked.yaml": "iglu:com.acme/click/jsonschema/1-0-0",
		"dotdot.yaml": "iglu:com.acme/user/jsonschema/3-0-0",
		"folder.yaml": "iglu:com.acme/click/jsonschema/1-0-0",
		"chain.yaml":  "iglu:com.acme/click/jsonschema/1-0-0",
		"root.yaml":   "iglu:com.acme/product/jsonschema/2-0-0",
		"five.yaml":   "iglu:com.acme/click/jsonschema/1-0-0",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("expected the versions at the merge base\nwant: %v\ngot:  %v", want, got)
	}
}

func Test_MaybeResourcesAtMergeBase_ReportsRefsItCannotResolveAtBase(t *testing.T) {
	cases := []struct {
		name    string
		ref     string
		message string
	}{
		{"added after the base", "../data-structures/later.yaml", "data structure file ../data-structures/later.yaml not found"},
		{"a folder", "../data-structures", "data structure file ../data-structures not found"},
		{"a link to nowhere", "../data-structures/dangling.yaml", "data structure file ../data-structures/dangling.yaml not found"},
		{"outside the repository", "../../outside.yaml", "could not read data structure file ../../outside.yaml: path "},
		{"the folder above the repository", "../..", "is outside the git repository"},
		{"a file used as a folder", "../data-structures/click.yaml/click.yaml", "data structure file ../data-structures/click.yaml/click.yaml not found"},
		{"a folder behind a link", "../folder-link", "data structure file ../folder-link not found"},
		{"a folder link out of the repository", "../outside-link/click.yaml", "data structure file ../outside-link/click.yaml not found"},
		{"a folder link to an absolute path", "../absolute-link/click.yaml", "data structure file ../absolute-link/click.yaml not found"},
		{"a link to the repository itself", "../root-link", "data structure file ../root-link not found"},
		{"links that loop", "../loop-a/click.yaml", "data structure file ../loop-a/click.yaml not found"},
		{"more links than are followed", "../hop-1/click.yaml", "data structure file ../hop-1/click.yaml not found"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			isolateGitInTest(t)
			repo := t.TempDir()
			gitInTest(t, repo, "init", "-q", "-b", "main")
			writeInTest(t, filepath.Join(repo, "data-structures", "click.yaml"), dataStructureInTest("event", "click", "1-0-0"))
			links := map[string]string{
				filepath.Join("data-structures", "dangling.yaml"): "nowhere.yaml",
				"folder-link":   "data-structures",
				"outside-link":  filepath.Join("..", "elsewhere"),
				"absolute-link": "/etc",
				"root-link":     ".",
				"loop-a":        "loop-b",
				"loop-b":        "loop-a",
				"hop-1":         "hop-2",
				"hop-2":         "hop-3",
				"hop-3":         "hop-4",
				"hop-4":         "hop-5",
				"hop-5":         "hop-6",
				"hop-6":         "data-structures",
			}
			for name, target := range links {
				if err := os.Symlink(target, filepath.Join(repo, name)); err != nil {
					t.Fatal(err)
				}
			}
			writeInTest(t, filepath.Join(repo, "tracking", "dp.yaml"), fmt.Sprintf(dataProductWithRefAtBaseInTest, c.ref))
			gitInTest(t, repo, "add", ".")
			gitInTest(t, repo, "commit", "-q", "-m", "base")
			gitInTest(t, repo, "checkout", "-q", "-b", "feature")
			writeInTest(t, filepath.Join(repo, "data-structures", "later.yaml"), dataStructureInTest("event", "later", "1-0-0"))
			gitInTest(t, repo, "add", ".")
			gitInTest(t, repo, "commit", "-q", "-m", "add a data structure")

			res, err := MaybeResourcesAtMergeBase(context.Background(), repo, "main", []string{filepath.Join(repo, "tracking")})

			if err == nil || !strings.Contains(err.Error(), c.message) {
				t.Fatalf("expected %q in the error, got: %v", c.message, err)
			}
			wantPrefix := "could not resolve data structure references at "
			wantPlace := ", where the branch started from main: "
			wantPath := "dp.yaml: /data/eventSpecifications/0/event/source: "
			for _, want := range []string{wantPrefix, wantPlace, wantPath} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("expected %q in the error, got: %v", want, err)
				}
			}
			if res != nil {
				t.Errorf("expected no resources next to an error, got: %v", res)
			}
		})
	}
}
