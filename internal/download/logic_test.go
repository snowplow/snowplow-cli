/*
Copyright (c) 2013-present Snowplow Analytics Ltd.
All rights reserved.
This software is made available by Snowplow Analytics, Ltd.,
under the terms of the Snowplow Limited Use License Agreement, Version 1.0
located at https://docs.snowplow.io/limited-use-license-1.0
BY INSTALLING, DOWNLOADING, ACCESSING, USING OR DISTRIBUTING ANY PORTION
OF THE SOFTWARE, YOU AGREE TO THE TERMS OF SUCH LICENSE AGREEMENT.
*/

package download

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/snowplow/snowplow-cli/internal/console"
	"github.com/snowplow/snowplow-cli/internal/util"
)

type dataStructuresTransport struct {
	failListing bool
	requests    int
}

func (m *dataStructuresTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	m.requests++
	respond := func(body string) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	}
	switch {
	case m.failListing:
		return nil, errors.New("listing failed")
	case strings.HasSuffix(req.URL.Path, "/data-structures/v1/schemas/versions"):
		return respond(`[{"self": {"vendor": "com.acme", "name": "click", "format": "jsonschema", "version": "1-0-1"}, "type": "object"}]`)
	case strings.HasSuffix(req.URL.Path, "/data-structures/v1"):
		return respond(`[{"hash": "h", "vendor": "com.acme", "name": "click", "format": "jsonschema", "meta": {"hidden": false, "schemaType": "event", "customData": {}}, "deployments": [{"version": "1-0-1", "env": "DEV", "contentHash": "c"}]}]`)
	}
	return nil, errors.New("unexpected request " + req.URL.Path)
}

func clientInTest(transport http.RoundTripper) *console.ApiClient {
	return &console.ApiClient{Http: &http.Client{Transport: transport}, Jwt: "token", BaseUrl: "https://console.test/api/msc/v1/organizations/org", OrgId: "org"}
}

func Test_downloadDataStructures(t *testing.T) {
	ctx := context.Background()

	notAsked := &dataStructuresTransport{}
	written, err := downloadDataStructures(ctx, clientInTest(notAsked), util.Files{ExtentionPreference: "yaml"}, true)
	if err != nil || written != nil || notAsked.requests != 0 {
		t.Errorf("expected nothing to be downloaded without a folder for data structures, got %v %v after %d requests", written, err, notAsked.requests)
	}

	root := t.TempDir()
	dir := filepath.Join(root, "data-structures")
	tracking := filepath.Join(root, "data-products")
	written, err = downloadDataStructures(ctx, clientInTest(&dataStructuresTransport{}), util.Files{DataProductsLocation: tracking, DataStructuresLocation: dir, ExtentionPreference: "yaml"}, true)
	file := filepath.Join(dir, "com.acme", "click.yaml")
	if err != nil || len(written) != 1 || written[file].Meta.SchemaType != "event" {
		t.Fatalf("expected the data structure to be written to %s, got %v %v", file, written, err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Errorf("expected %s on disk: %v", file, err)
	}

	written, err = downloadDataStructures(ctx, clientInTest(&dataStructuresTransport{failListing: true}), util.Files{DataProductsLocation: tracking, DataStructuresLocation: dir, ExtentionPreference: "yaml"}, true)
	if err == nil || written != nil {
		t.Errorf("expected the failed listing to be reported, got %v %v", written, err)
	}

	notAFolder := filepath.Join(dir, "com.acme", "click.yaml")
	written, err = downloadDataStructures(ctx, clientInTest(&dataStructuresTransport{}), util.Files{DataProductsLocation: tracking, DataStructuresLocation: notAFolder, ExtentionPreference: "yaml"}, true)
	if err == nil || written != nil {
		t.Errorf("expected a folder that cannot be written to be reported, got %v %v", written, err)
	}
}

func Test_downloadDataStructures_RefusesTrackingPlansInsideTheDataStructuresFolder(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	if err := os.MkdirAll(filepath.Join(root, "linked-schemas", "com.acme"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "linked-schemas", "com.acme"), filepath.Join(root, "plans-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "linked-schemas"), filepath.Join(root, "schemas-link")); err != nil {
		t.Fatal(err)
	}
	for _, linked := range []string{filepath.Join("apps-plans", "source-apps"), filepath.Join("images-plans", "images")} {
		if err := os.MkdirAll(filepath.Join(root, filepath.Dir(linked)), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(root, "linked-schemas", "com.acme"), filepath.Join(root, linked)); err != nil {
			t.Fatal(err)
		}
	}
	cases := map[string]struct {
		dataProducts   string
		dataStructures string
		refused        bool
	}{
		"inside":                               {filepath.Join(root, "schemas", "com.acme"), filepath.Join(root, "schemas"), true},
		"inside, relative":                     {filepath.Join("schemas", "com.acme"), "./schemas", true},
		"inside through a link to the plans":   {filepath.Join(root, "plans-link"), filepath.Join(root, "linked-schemas"), true},
		"inside through a link to the schemas": {filepath.Join(root, "linked-schemas", "com.acme", "plans"), filepath.Join(root, "schemas-link"), true},
		"next to a link":                       {filepath.Join(root, "plans"), filepath.Join(root, "schemas-link"), false},
		"source apps linked into the schemas":  {filepath.Join(root, "apps-plans"), filepath.Join(root, "linked-schemas"), true},
		"images linked into the schemas":       {filepath.Join(root, "images-plans"), filepath.Join(root, "linked-schemas"), true},
		"the same folder":                      {filepath.Join(root, "schemas"), filepath.Join(root, "schemas"), true},
		"next to it":                           {filepath.Join(root, "data-products"), filepath.Join(root, "data-structures"), false},
		"with a longer name":                   {filepath.Join(root, "schemas-tracking"), filepath.Join(root, "schemas"), false},
		"around it":                            {filepath.Join(root, "tracking"), filepath.Join(root, "tracking", "data-structures"), false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			transport := &dataStructuresTransport{}
			files := util.Files{DataProductsLocation: c.dataProducts, SourceAppsLocation: "source-apps", ImagesLocation: "images", DataStructuresLocation: c.dataStructures, ExtentionPreference: "yaml"}

			written, err := downloadDataStructures(context.Background(), clientInTest(transport), files, true)

			if c.refused && (err == nil || written != nil || transport.requests != 0 || !strings.Contains(err.Error(), "cannot be inside the data structures folder")) {
				t.Errorf("expected the layout to be refused before any request, got %v %v after %d requests", written, err, transport.requests)
			}
			if !c.refused && (err != nil || len(written) != 1) {
				t.Errorf("expected the layout to be accepted, got %v %v", written, err)
			}
		})
	}
}

func Test_realPath(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "deep", "tracking")
	if err := os.MkdirAll(target, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	resolved, err := realPath(link)
	if err != nil || resolved != target {
		t.Errorf("expected the folder behind the link, got %s %v", resolved, err)
	}
	missing, err := realPath(filepath.Join(root, "not-there-yet"))
	if err != nil || missing != filepath.Join(root, "not-there-yet") {
		t.Errorf("expected a folder that is not there yet to be kept as it is, got %s %v", missing, err)
	}
	behindLink, err := realPath(filepath.Join(link, "not", "there-yet"))
	if err != nil || behindLink != filepath.Join(target, "not", "there-yet") {
		t.Errorf("expected the part that exists to be resolved, got %s %v", behindLink, err)
	}
	t.Chdir(root)
	relative, err := realPath("link")
	if err != nil || relative != target {
		t.Errorf("expected a relative path to be resolved, got %s %v", relative, err)
	}
}

const downloadableDataProducts = `{
  "data": [{"id": "dp", "name": "shop", "status": "draft", "sourceApplications": ["sa"], "eventSpecs": [{"id": "es"}]}],
  "includes": {"eventSpecs": [{"id": "es", "name": "Click", "status": "draft", "sourceApplications": ["sa"], "dataProductId": "dp",
    "event": {"source": "iglu:com.acme/click/jsonschema/1-0-1"}, "entities": {"tracked": [], "enriched": []}}]}
}`

const downloadableSourceApps = `{"data": [{"id": "sa", "name": "web", "appIds": ["web"], "entities": {"tracked": [], "enriched": []}}]}`

type everythingTransport struct {
	dataStructuresTransport
}

func (m *everythingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	respond := func(body string) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	}
	switch {
	case strings.Contains(req.URL.Path, "/data-products/v2"):
		return respond(downloadableDataProducts)
	case strings.Contains(req.URL.Path, "/source-apps/v1"):
		return respond(downloadableSourceApps)
	}
	return m.dataStructuresTransport.RoundTrip(req)
}

func Test_DownloadDataProductsAndRelatedResources_WritesRefsThatLeadToTheFiles(t *testing.T) {
	root := t.TempDir()
	behindLink := filepath.Join(root, "project", "nested")
	if err := os.MkdirAll(behindLink, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(behindLink, filepath.Join(root, "work")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	cases := map[string]struct {
		dataProducts   string
		dataStructures string
		ref            string
	}{
		"relative folders":              {"data-products", "./data-structures", "../data-structures/com.acme/click.yaml"},
		"data structures in the plans":  {"tracking", filepath.Join("tracking", "schemas"), "./schemas/com.acme/click.yaml"},
		"absolute folders":              {filepath.Join(root, "abs", "plans"), filepath.Join(root, "abs", "ds"), "../ds/com.acme/click.yaml"},
		"plans behind a linked folder":  {filepath.Join(root, "work", "plans"), filepath.Join(root, "schemas"), "../../schemas/com.acme/click.yaml"},
		"relative and absolute folders": {"mixed", filepath.Join(root, "mixed-ds"), "../mixed-ds/com.acme/click.yaml"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			files := util.Files{DataProductsLocation: c.dataProducts, SourceAppsLocation: "source-apps", ExtentionPreference: "yaml", ImagesLocation: "images", DataStructuresLocation: c.dataStructures}

			err := DownloadDataProductsAndRelatedResources(files, context.Background(), clientInTest(&everythingTransport{}), true, false)
			if err != nil {
				t.Fatalf("download failed: %v", err)
			}

			written, err := os.ReadFile(filepath.Join(c.dataProducts, "shop.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(written), "$ref: "+c.ref+"\n") {
				t.Fatalf("expected the ref %s, got:\n%s", c.ref, written)
			}
			if _, err := os.Stat(filepath.Join(c.dataProducts, filepath.FromSlash(c.ref))); err != nil {
				t.Errorf("expected the ref to lead to the data structure from the folder as it was given: %v", err)
			}
		})
	}
}

func Test_DownloadDataProductsAndRelatedResources_StopsWhenDataStructuresCannotBeDownloaded(t *testing.T) {
	dir := t.TempDir()
	transport := &dataProductsThenFailingDataStructures{}
	files := util.Files{DataProductsLocation: filepath.Join(dir, "data-products"), SourceAppsLocation: "source-apps", ExtentionPreference: "yaml", ImagesLocation: "images", DataStructuresLocation: filepath.Join(dir, "data-structures")}

	err := DownloadDataProductsAndRelatedResources(files, context.Background(), clientInTest(transport), true, false)

	if err == nil || !strings.Contains(err.Error(), "listing failed") {
		t.Errorf("expected the data structures failure to stop the download, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "data-products")); !os.IsNotExist(statErr) {
		t.Errorf("expected no tracking plans to be written, got %v", statErr)
	}
}

type dataProductsThenFailingDataStructures struct{}

func (m *dataProductsThenFailingDataStructures) RoundTrip(req *http.Request) (*http.Response, error) {
	respond := func(body string) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	}
	switch {
	case strings.Contains(req.URL.Path, "/data-products/v2"):
		return respond(`{"data": [], "includes": {"eventSpecs": []}}`)
	case strings.Contains(req.URL.Path, "/source-apps/v1"):
		return respond(`{"data": []}`)
	}
	return nil, errors.New("listing failed")
}
