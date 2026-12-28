/*
Copyright (c) 2013-present Snowplow Analytics Ltd.
All rights reserved.
This software is made available by Snowplow Analytics, Ltd.,
under the terms of the Snowplow Limited Use License Agreement, Version 1.0
located at https://docs.snowplow.io/limited-use-license-1.0
BY INSTALLING, DOWNLOADING, ACCESSING, USING OR DISTRIBUTING ANY PORTION
OF THE SOFTWARE, YOU AGREE TO THE TERMS OF SUCH LICENSE AGREEMENT.
*/

package validation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/snowplow/snowplow-cli/internal/console"
	"github.com/snowplow/snowplow-cli/internal/logging"
	"github.com/snowplow/snowplow-cli/internal/util"
)

type deploymentInTest struct {
	version string
	env     string
}

func listedInTest(name string, schemaType string, deployments ...deploymentInTest) string {
	var listed []string
	for _, d := range deployments {
		listed = append(listed, fmt.Sprintf(`{"version": %q, "env": %q, "contentHash": "hash-of-%s-%s"}`, d.version, d.env, name, d.version))
	}
	return fmt.Sprintf(
		`{"hash": "hash-%s", "vendor": "com.example", "name": %q, "format": "jsonschema", "meta": {"hidden": false, "schemaType": %q, "customData": {}}, "deployments": [%s]}`,
		name, name, schemaType, strings.Join(listed, ","),
	)
}

type referencedTransport struct {
	t           *testing.T
	listing     []string
	history     map[string]string
	invalid     bool
	failOn      string
	central     []string
	writes      []string
	listingGets int
}

func (m *referencedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if m.failOn != "" && strings.HasSuffix(req.Method+" "+req.URL.Path, m.failOn) {
		return nil, errors.New("request failed: " + m.failOn)
	}
	if req.Method == http.MethodGet {
		return m.read(req)
	}
	return m.write(req)
}

func (m *referencedTransport) read(req *http.Request) (*http.Response, error) {
	path := req.URL.Path
	switch {
	case strings.Contains(req.URL.Host, "iglu.snplow.net"):
		central, err := json.Marshal(append([]string{}, m.central...))
		if err != nil {
			return nil, err
		}
		return m.respond(req, http.StatusOK, string(central))
	case strings.HasSuffix(path, "/destinations/v3"):
		return m.respond(req, http.StatusOK, `[]`)
	case strings.HasSuffix(path, "/data-structures/v1"):
		m.listingGets++
		return m.respond(req, http.StatusOK, "["+strings.Join(m.listing, ",")+"]")
	case strings.HasSuffix(path, "/deployments"):
		history, known := m.history[filepath.Base(filepath.Dir(path))]
		if !known {
			history = `[]`
		}
		return m.respond(req, http.StatusOK, history)
	}
	m.t.Errorf("unexpected request %s %s", req.Method, path)
	return nil, errors.New("unexpected request")
}

func (m *referencedTransport) write(req *http.Request) (*http.Response, error) {
	path := req.URL.Path
	switch {
	case req.Method == http.MethodPost && strings.HasSuffix(path, "/validation-requests"):
		m.writes = append(m.writes, "validate")
		if m.invalid {
			return m.respond(req, http.StatusCreated, `{"success": false, "errors": ["not a schema"]}`)
		}
		return m.respond(req, http.StatusCreated, `{"success": true}`)
	case req.Method == http.MethodPost && strings.HasSuffix(path, "/deployment-requests"):
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		var deployment struct {
			Name    string `json:"name"`
			Version string `json:"version"`
			Source  string `json:"source"`
			Target  string `json:"target"`
		}
		if err := json.Unmarshal(body, &deployment); err != nil {
			return nil, err
		}
		m.writes = append(m.writes, fmt.Sprintf("deploy %s %s %s->%s", deployment.Name, deployment.Version, deployment.Source, deployment.Target))
		return m.respond(req, http.StatusCreated, `{"success": true}`)
	case req.Method == http.MethodPatch && strings.HasSuffix(path, "/meta"):
		m.writes = append(m.writes, "lock")
		return m.respond(req, http.StatusOK, `{}`)
	}
	m.t.Errorf("unexpected request %s %s", req.Method, path)
	return nil, errors.New("unexpected request")
}

func (m *referencedTransport) respond(req *http.Request, status int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

func withPublishedHashes(t *testing.T, listing []string, localByFile map[string]util.LocalDataStructures) []string {
	t.Helper()
	published := []string{}
	for _, listed := range listing {
		for _, local := range localByFile {
			for _, ds := range local {
				hash, err := ds.DataStructure.GetContentHash()
				if err != nil {
					t.Fatal(err)
				}
				parts := strings.Split(ds.Uri, "/")
				listed = strings.ReplaceAll(listed, fmt.Sprintf("hash-of-%s-%s", parts[1], parts[3]), hash)
			}
		}
		published = append(published, listed)
	}
	return published
}

func referencedProject(t *testing.T) (string, map[string]util.LocalDataStructures) {
	t.Helper()
	root := t.TempDir()
	tracking, dpFile := writeRefProject(t, root, "1-0-1")
	writeRefFile(t, dpFile, fmt.Sprintf(refDataProduct, 0))
	writeRefFile(t, filepath.Join(tracking, "web.yaml"), fmt.Sprintf(unpublishedRefSourceApp, "{$ref: ../data-structures/cart.yaml}"))
	writeRefFile(t, filepath.Join(root, "data-structures", "unreferenced.yaml"), fmt.Sprintf(refDataStructure, "event", "unreferenced", "1-0-0"))
	ctx := logging.ContextWithLogger(context.Background(), slog.New(slog.DiscardHandler))
	_, localByFile, err := ReadResourcesResolvingDataStructureRefs(ctx, []string{tracking}, root, false)
	if err != nil {
		t.Fatal(err)
	}
	return root, localByFile
}

type ensurePublishedCase struct {
	name    string
	target  console.DataStructureEnv
	publish bool
	dryRun  bool
	listing []string
	history map[string]string
	invalid bool
	changed bool
	central []string
	failOn  string
	err     string
	writes  []string
	prod    []string
}

const (
	notPublishedInTest = "data structures referenced from tracking plans or source applications are not published yet:\n"
	differInTest       = "data structures referenced from tracking plans or source applications differ from the version published under the same number:\n"
	orPublishInTest    = "\nor run this command with --publish-data-structures"
)

func devInTest(version string) deploymentInTest  { return deploymentInTest{version, "DEV"} }
func prodInTest(version string) deploymentInTest { return deploymentInTest{version, "PROD"} }

func checkoutInTest(deployments ...deploymentInTest) string {
	return listedInTest("checkout", "event", deployments...)
}

func cartInTest(deployments ...deploymentInTest) string {
	return listedInTest("cart", "entity", deployments...)
}

func runEnsurePublishedCases(t *testing.T, cases []ensurePublishedCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root, localByFile := referencedProject(t)
			listing := c.listing
			history := maps.Clone(c.history)
			if !c.changed {
				listing = withPublishedHashes(t, c.listing, localByFile)
				for hash, deployments := range c.history {
					history[hash] = withPublishedHashes(t, []string{deployments}, localByFile)[0]
				}
			}
			transport := &referencedTransport{t: t, listing: listing, history: history, invalid: c.invalid, failOn: c.failOn, central: c.central}
			ctx := logging.ContextWithLogger(context.Background(), slog.New(slog.DiscardHandler))
			referenced := ReferencedDataStructures{Target: c.target, Publish: c.publish, DryRun: c.dryRun, ManagedFrom: "cli", BasePath: root}

			err := referenced.EnsurePublished(ctx, createMockDataProductClient(transport), localByFile)

			assertEnsurePublished(t, c, err, transport.writes)
		})
	}
}

func assertEnsurePublished(t *testing.T, c ensurePublishedCase, err error, writes []string) {
	t.Helper()
	switch {
	case c.err == "" && err != nil:
		t.Fatalf("unexpected error: %v", err)
	case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
		t.Fatalf("unexpected error\nwant: %s\ngot:  %v", c.err, err)
	case strings.Contains(c.err, "\n") && err.Error() != c.err:
		t.Fatalf("unexpected error\nwant: %s\ngot:  %v", c.err, err)
	}
	devWrites := writes[:min(len(c.writes), len(writes))]
	prodWrites := slices.Sorted(slices.Values(writes[len(devWrites):]))
	if !reflect.DeepEqual(devWrites, c.writes) && len(c.writes)+len(devWrites) > 0 {
		t.Errorf("unexpected writes for dev\nwant: %v\ngot:  %v", c.writes, writes)
	}
	if !reflect.DeepEqual(prodWrites, c.prod) && len(c.prod)+len(prodWrites) > 0 {
		t.Errorf("unexpected writes for prod\nwant: %v\ngot:  %v", c.prod, writes)
	}
}

func TestReferencedDataStructures_EnsurePublished_Sync(t *testing.T) {
	runEnsurePublishedCases(t, []ensurePublishedCase{
		{
			name:    "sync, a file that differs from the version published under its number",
			target:  console.DEV,
			publish: true,
			changed: true,
			listing: []string{checkoutInTest(devInTest("1-0-1")), cartInTest(devInTest("1-0-0"))},
			err: differInTest +
				"  data-structures/cart.yaml (iglu:com.example/cart/jsonschema/1-0-0) differs from dev\n" +
				"  data-structures/checkout.yaml (iglu:com.example/checkout/jsonschema/1-0-1) differs from dev\n" +
				"raise their version\n" +
				"or publish the change to dev first:\n" +
				"  snowplow-cli ds publish dev data-structures/cart.yaml data-structures/checkout.yaml",
		},
		{
			name:    "sync, an older version that differs from what was published under its number",
			target:  console.DEV,
			publish: true,
			listing: []string{checkoutInTest(devInTest("1-0-2")), cartInTest(devInTest("1-0-0"))},
			history: map[string]string{"hash-checkout": `[{"version": "1-0-1", "env": "DEV", "contentHash": "something-else"}, {"version": "1-0-2", "env": "DEV", "contentHash": "latest"}]`},
			err: differInTest +
				"  data-structures/checkout.yaml (iglu:com.example/checkout/jsonschema/1-0-1) differs from dev\n" +
				"raise their version\n" +
				"or publish the change to dev first:\n" +
				"  snowplow-cli ds publish dev data-structures/checkout.yaml",
		},
		{
			name:    "sync, a version that is only on prod and differs from it",
			target:  console.DEV,
			publish: true,
			listing: []string{checkoutInTest(devInTest("1-0-2")), cartInTest(devInTest("1-0-0"))},
			history: map[string]string{"hash-checkout": `[{"version": "1-0-1", "env": "PROD", "contentHash": "something-else"}]`},
			err: differInTest +
				"  data-structures/checkout.yaml (iglu:com.example/checkout/jsonschema/1-0-1) differs from prod\n" +
				"raise their version",
		},
		{
			name:    "sync, a version that is only on prod and is the same",
			target:  console.DEV,
			listing: []string{checkoutInTest(devInTest("1-0-2")), cartInTest(devInTest("1-0-0"))},
			history: map[string]string{"hash-checkout": `[{"version": "1-0-1", "env": "PROD", "contentHash": "hash-of-checkout-1-0-1"}]`},
		},
		{
			name:    "sync, a local copy of a schema from Iglu Central",
			target:  console.DEV,
			publish: true,
			central: []string{"iglu:com.example/cart/jsonschema/1-0-0", "iglu:com.example/checkout/jsonschema/1-0-1"},
			listing: []string{checkoutInTest(devInTest("1-0-1"))},
			err: "data structures referenced from tracking plans or source applications are schemas from Iglu Central:\n" +
				"  data-structures/cart.yaml (iglu:com.example/cart/jsonschema/1-0-0)\n" +
				"refer to them by their iglu uri instead of a file",
		},
		{
			name:    "sync, what prod holds does not matter and is not asked for",
			target:  console.DEV,
			listing: []string{checkoutInTest(devInTest("1-0-1")), cartInTest(devInTest("1-0-0"))},
			history: map[string]string{"hash-checkout": `[{"version": "1-0-1", "env": "PROD", "contentHash": "before-the-change"}]`},
			failOn:  "/deployments",
		},
		{
			name:    "sync, everything on dev",
			target:  console.DEV,
			listing: []string{checkoutInTest(devInTest("1-0-1")), cartInTest(devInTest("1-0-0"))},
		},
		{
			name:    "sync, a version behind the latest one",
			target:  console.DEV,
			listing: []string{checkoutInTest(devInTest("1-0-2")), cartInTest(prodInTest("1-0-0"))},
			history: map[string]string{"hash-checkout": `[{"version": "1-0-1", "env": "DEV", "contentHash": "hash-of-checkout-1-0-1"}, {"version": "1-0-2", "env": "DEV", "contentHash": "latest"}]`},
		},
		{
			name:    "sync, one version and one data structure are not in Console",
			target:  console.DEV,
			listing: []string{checkoutInTest(devInTest("1-0-0"))},
			err: notPublishedInTest +
				"  data-structures/cart.yaml (iglu:com.example/cart/jsonschema/1-0-0) is not in Snowplow Console\n" +
				"  data-structures/checkout.yaml (iglu:com.example/checkout/jsonschema/1-0-1) is not in Snowplow Console\n" +
				"publish them first:\n" +
				"  snowplow-cli ds publish dev data-structures/cart.yaml data-structures/checkout.yaml" + orPublishInTest,
		},
		{
			name:    "sync, publishes only the missing version",
			target:  console.DEV,
			publish: true,
			listing: []string{checkoutInTest(devInTest("1-0-0"), prodInTest("1-0-0")), cartInTest(devInTest("1-0-0"))},
			writes:  []string{"validate", "validate", "deploy checkout 1-0-1 VALIDATED->DEV", "lock"},
		},
		{
			name:    "sync, creates a data structure Console does not have",
			target:  console.DEV,
			publish: true,
			listing: []string{checkoutInTest(devInTest("1-0-1"))},
			writes:  []string{"validate", "validate", "deploy cart 1-0-0 VALIDATED->DEV", "lock"},
		},
		{
			name:    "sync, dry run validates and publishes nothing",
			target:  console.DEV,
			publish: true,
			dryRun:  true,
			listing: []string{checkoutInTest(devInTest("1-0-0")), cartInTest(devInTest("1-0-0"))},
			writes:  []string{"validate"},
		},
		{
			name:    "sync, a data structure Console refuses is not published",
			target:  console.DEV,
			publish: true,
			invalid: true,
			listing: []string{checkoutInTest(devInTest("1-0-0")), cartInTest(devInTest("1-0-0"))},
			err:     "1 validation failures",
			writes:  []string{"validate"},
		},
	})
}

func TestReferencedDataStructures_EnsurePublished_Release(t *testing.T) {
	runEnsurePublishedCases(t, []ensurePublishedCase{
		{
			name:    "release, a version that was changed on dev after it went to prod",
			target:  console.PROD,
			publish: true,
			listing: []string{checkoutInTest(devInTest("1-0-1")), cartInTest(devInTest("1-0-0"), deploymentInTest{"1-0-0", "PROD"})},
			history: map[string]string{"hash-checkout": `[{"version": "1-0-1", "env": "PROD", "contentHash": "before-the-change"}]`},
			err: differInTest +
				"  data-structures/checkout.yaml (iglu:com.example/checkout/jsonschema/1-0-1) differs from prod\n" +
				"raise their version",
		},
		{
			name:    "release, everything on prod",
			target:  console.PROD,
			listing: []string{checkoutInTest(devInTest("1-0-1"), prodInTest("1-0-1")), cartInTest(prodInTest("1-0-0"))},
		},
		{
			name:    "release, one is on dev only and one is nowhere",
			target:  console.PROD,
			listing: []string{checkoutInTest(devInTest("1-0-1"), prodInTest("1-0-0"))},
			err: notPublishedInTest +
				"  data-structures/cart.yaml (iglu:com.example/cart/jsonschema/1-0-0) is not in Snowplow Console\n" +
				"  data-structures/checkout.yaml (iglu:com.example/checkout/jsonschema/1-0-1) is not on prod\n" +
				"publish them first:\n" +
				"  snowplow-cli ds publish dev data-structures/cart.yaml\n" +
				"  snowplow-cli ds publish prod data-structures/cart.yaml data-structures/checkout.yaml" + orPublishInTest,
		},
		{
			name:    "release, only prod is missing",
			target:  console.PROD,
			listing: []string{checkoutInTest(devInTest("1-0-1")), cartInTest(prodInTest("1-0-0"))},
			err: notPublishedInTest +
				"  data-structures/checkout.yaml (iglu:com.example/checkout/jsonschema/1-0-1) is not on prod\n" +
				"publish them first:\n" +
				"  snowplow-cli ds publish prod data-structures/checkout.yaml" + orPublishInTest,
		},
		{
			name:    "release, publishes to dev and then to prod",
			target:  console.PROD,
			publish: true,
			listing: []string{checkoutInTest(devInTest("1-0-0"), prodInTest("1-0-0")), cartInTest(devInTest("1-0-0"))},
			writes:  []string{"validate", "validate", "deploy checkout 1-0-1 VALIDATED->DEV", "lock"},
			prod:    []string{"deploy cart 1-0-0 DEV->PROD", "deploy checkout 1-0-1 DEV->PROD", "lock", "lock"},
		},
		{
			name:    "release, publishes to prod what is already on dev",
			target:  console.PROD,
			publish: true,
			listing: []string{checkoutInTest(devInTest("1-0-1"), prodInTest("1-0-1")), cartInTest(devInTest("1-0-0"))},
			prod:    []string{"deploy cart 1-0-0 DEV->PROD", "lock"},
		},
		{
			name:    "release, dry run publishes nothing",
			target:  console.PROD,
			publish: true,
			dryRun:  true,
			listing: []string{checkoutInTest(devInTest("1-0-1")), cartInTest(devInTest("1-0-0"))},
		},
	})
}

func TestReferencedDataStructures_EnsurePublished_Failures(t *testing.T) {
	runEnsurePublishedCases(t, []ensurePublishedCase{
		{
			name:    "the listing cannot be read",
			target:  console.DEV,
			listing: []string{},
			failOn:  "GET /api/msc/v1/organizations/fake-org/data-structures/v1",
			err:     "request failed",
		},
		{
			name:    "the deployments of a data structure cannot be read",
			target:  console.PROD,
			listing: []string{checkoutInTest(devInTest("1-0-1")), cartInTest(prodInTest("1-0-0"))},
			failOn:  "/deployments",
			err:     "request failed",
		},
		{
			name:    "publishing to dev fails",
			target:  console.PROD,
			publish: true,
			listing: []string{checkoutInTest(devInTest("1-0-0"), prodInTest("1-0-0")), cartInTest(prodInTest("1-0-0"))},
			failOn:  "POST /api/msc/v1/organizations/fake-org/data-structures/v1/deployment-requests",
			err:     "request failed",
			writes:  []string{"validate", "validate"},
		},
	})
}

func TestReferencedDataStructures_EnsurePublished_NothingReferenced(t *testing.T) {
	ctx := logging.ContextWithLogger(context.Background(), slog.New(slog.DiscardHandler))
	referenced := ReferencedDataStructures{Target: console.PROD, Publish: true}

	for _, localByFile := range []map[string]util.LocalDataStructures{nil, {}, {"/t/dp.yaml": {}}} {
		err := referenced.EnsurePublished(ctx, createMockDataProductClient(noRequestsTransport{t}), localByFile)
		if err != nil {
			t.Errorf("expected nothing to do without references, got %v", err)
		}
	}
}

func TestReferencedDataStructures_EnsurePublished_ReadsTheListingAgainBeforeProd(t *testing.T) {
	root, localByFile := referencedProject(t)
	transport := &referencedTransport{t: t, listing: []string{listedInTest("checkout", "event", deploymentInTest{"1-0-0", "DEV"})}}
	ctx := logging.ContextWithLogger(context.Background(), slog.New(slog.DiscardHandler))
	referenced := ReferencedDataStructures{Target: console.PROD, Publish: true, BasePath: root}

	err := referenced.EnsurePublished(ctx, createMockDataProductClient(transport), localByFile)
	if err != nil {
		t.Fatal(err)
	}

	if transport.listingGets != 3 {
		t.Errorf("expected the listing to be read for the deployment check, for dev and again for prod, got %d reads", transport.listingGets)
	}
}

func TestReferencedDataStructures_EnsurePublished_RefusesAFileThatIsNotAValidDataStructure(t *testing.T) {
	root, _ := referencedProject(t)
	writeRefFile(t, filepath.Join(root, "data-structures", "cart.yaml"), strings.Replace(fmt.Sprintf(refDataStructure, "entity", "cart", "1-0-0"), "  customData: {}\n", "", 1))
	ctx := logging.ContextWithLogger(context.Background(), slog.New(slog.DiscardHandler))
	_, localByFile, err := ReadResourcesResolvingDataStructureRefs(ctx, []string{filepath.Join(root, "tracking")}, root, false)
	if err != nil {
		t.Fatal(err)
	}
	transport := &referencedTransport{t: t, listing: withPublishedHashes(t, []string{listedInTest("checkout", "event", deploymentInTest{"1-0-1", "DEV"})}, localByFile)}
	referenced := ReferencedDataStructures{Target: console.DEV, Publish: true, BasePath: root}

	err = referenced.EnsurePublished(ctx, createMockDataProductClient(transport), localByFile)

	if err == nil || !strings.Contains(err.Error(), "cart.yaml") || len(transport.writes) != 0 {
		t.Errorf("expected the file to be refused before anything is sent, got %v, writes %v", err, transport.writes)
	}
}

func TestReferencedDataStructures_EnsurePublished_RefusesFilesWithTheSameSchemaKeyThatDiffer(t *testing.T) {
	root, _ := referencedProject(t)
	cart := fmt.Sprintf(refDataStructure, "entity", "cart", "1-0-0")
	writeRefFile(t, filepath.Join(root, "other", "cart.yaml"), strings.Replace(cart, "properties: {}", "properties: {size: {type: integer}}", 1))
	writeRefFile(t, filepath.Join(root, "copy", "cart.yaml"), cart)
	writeRefFile(t, filepath.Join(root, "tracking", "copy.yaml"), fmt.Sprintf(unpublishedRefSourceApp, "{$ref: ../copy/cart.yaml}"))
	ctx := logging.ContextWithLogger(context.Background(), slog.New(slog.DiscardHandler))
	read := func() map[string]util.LocalDataStructures {
		_, localByFile, err := ReadResourcesResolvingDataStructureRefs(ctx, []string{filepath.Join(root, "tracking")}, root, false)
		if err != nil {
			t.Fatal(err)
		}
		return localByFile
	}
	referenced := ReferencedDataStructures{Target: console.DEV, Publish: true, BasePath: root}
	transport := &referencedTransport{t: t}

	err := referenced.EnsurePublished(ctx, createMockDataProductClient(transport), read())
	if err != nil || !slices.Contains(transport.writes, "deploy cart 1-0-0 VALIDATED->DEV") {
		t.Fatalf("expected an identical copy to be published once, got %v, writes %v", err, transport.writes)
	}

	writeRefFile(t, filepath.Join(root, "tracking", "other.yaml"), fmt.Sprintf(unpublishedRefSourceApp, "{$ref: ../other/cart.yaml}"))
	err = referenced.EnsurePublished(ctx, createMockDataProductClient(noRequestsTransport{t}), read())

	want := "data-structures/cart.yaml and other/cart.yaml are both iglu:com.example/cart/jsonschema/1-0-0, but they differ"
	if err == nil || err.Error() != want {
		t.Errorf("unexpected error\nwant: %s\ngot:  %v", want, err)
	}
}

func TestReferencedDataStructures_EnsurePublished_AnnotatesEachFileOnce(t *testing.T) {
	root, localByFile := referencedProject(t)
	for _, local := range localByFile {
		for path, ds := range local {
			ds.File = filepath.Join(root, "data structures", filepath.Base(ds.File))
			local[path] = ds
		}
	}
	ctx := logging.ContextWithLogger(context.Background(), slog.New(slog.DiscardHandler))
	referenced := ReferencedDataStructures{Target: console.PROD, GhOut: true, BasePath: root}
	transport := &referencedTransport{t: t, listing: withPublishedHashes(t, []string{listedInTest("checkout", "event", deploymentInTest{"1-0-1", "DEV"})}, localByFile)}

	var err error
	annotations := stdoutInTest(t, func() {
		err = referenced.EnsurePublished(ctx, createMockDataProductClient(transport), localByFile)
	})

	message := "data structures referenced from tracking plans or source applications are not published yet:" +
		"%0A  data structures/cart.yaml (iglu:com.example/cart/jsonschema/1-0-0) is not in Snowplow Console" +
		"%0A  data structures/checkout.yaml (iglu:com.example/checkout/jsonschema/1-0-1) is not on prod" +
		"%0Apublish them first:%0A  snowplow-cli ds publish dev 'data structures/cart.yaml'" +
		"%0A  snowplow-cli ds publish prod 'data structures/cart.yaml' 'data structures/checkout.yaml'" +
		"%0Aor run this command with --publish-data-structures\n"
	want := "::error file=data structures/cart.yaml::" + message + "::error file=data structures/checkout.yaml::" + message
	if err == nil || annotations != want {
		t.Errorf("unexpected annotations\nwant: %s\ngot:  %s (error %v)", want, annotations, err)
	}
}

func TestReferencedDataStructures_EnsurePublished_AnnotatesFilesThatDiffer(t *testing.T) {
	root, localByFile := referencedProject(t)
	ctx := logging.ContextWithLogger(context.Background(), slog.New(slog.DiscardHandler))
	referenced := ReferencedDataStructures{Target: console.PROD, GhOut: true, BasePath: root}
	listing := []string{listedInTest("checkout", "event", deploymentInTest{"1-0-1", "DEV"}, deploymentInTest{"1-0-1", "PROD"})}
	transport := &referencedTransport{t: t, listing: listing}

	var err error
	annotations := stdoutInTest(t, func() {
		err = referenced.EnsurePublished(ctx, createMockDataProductClient(transport), localByFile)
	})

	want := "::error file=data-structures/checkout.yaml::data structures referenced from tracking plans or source applications differ from the version published under the same number:" +
		"%0A  data-structures/checkout.yaml (iglu:com.example/checkout/jsonschema/1-0-1) differs from dev" +
		"%0A  data-structures/checkout.yaml (iglu:com.example/checkout/jsonschema/1-0-1) differs from prod" +
		"%0Araise their version%0Aor publish the change to dev first:%0A  snowplow-cli ds publish dev data-structures/checkout.yaml\n"
	if err == nil || annotations != want {
		t.Errorf("unexpected annotations\nwant: %s\ngot:  %s (error %v)", want, annotations, err)
	}
}

func Test_quotedFor(t *testing.T) {
	files := []string{"data-structures/com.acme/click_2.yaml", "data structures/cart.yaml", "it's/cart.yaml", "$HOME/cart.yaml"}

	posix := quotedFor("linux", files)
	wantPosix := `data-structures/com.acme/click_2.yaml 'data structures/cart.yaml' 'it'\''s/cart.yaml' '$HOME/cart.yaml'`
	if posix != wantPosix {
		t.Errorf("unexpected quoting\nwant: %s\ngot:  %s", wantPosix, posix)
	}

	windows := quotedFor("windows", []string{`data-structures\com.acme\click.yaml`, `C:\tracking\data structures\cart.yaml`})
	wantWindows := `data-structures\com.acme\click.yaml "C:\tracking\data structures\cart.yaml"`
	if windows != wantWindows {
		t.Errorf("unexpected quoting for cmd.exe\nwant: %s\ngot:  %s", wantWindows, windows)
	}

	if quotedFor("linux", nil) != "" || shellQuoted([]string{"a.yaml"}) != "a.yaml" {
		t.Errorf("expected no quotes where none are needed, got %q and %q", quotedFor("linux", nil), shellQuoted([]string{"a.yaml"}))
	}
}
