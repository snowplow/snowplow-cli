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
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/snowplow/snowplow-cli/internal/logging"
	"gopkg.in/yaml.v3"
)

const refDataStructure = `apiVersion: v1
resourceType: data-structure
meta:
  hidden: false
  schemaType: %s
  customData: {}
data:
  $schema: http://iglucentral.com/schemas/com.snowplowanalytics.self-desc/schema/jsonschema/1-0-0#
  self:
    vendor: com.example
    name: %s
    format: jsonschema
    version: %s
  type: object
  properties: {}
`

const refDataProduct = `apiVersion: v1
resourceType: data-product
resourceName: dbc68917-3bcb-4640-a165-483de5fc033c
data:
  name: checkout
  sourceApplications: []
  eventSpecifications:
    - resourceName: b57f712e-ee43-4e10-8b36-48a0f6f2e628
      name: Checkout Started
      version: %d
      description: A checkout started
      event:
        source:
          $ref: ../data-structures/checkout.yaml
      entities:
        tracked:
          - source:
              $ref: ../data-structures/cart.yaml
            minCardinality: 0
        enriched: []
`

const refRemoteDataProducts = `{
  "data": [{
    "id": "dbc68917-3bcb-4640-a165-483de5fc033c",
    "name": "checkout",
    "status": "draft",
    "sourceApplications": [],
    "eventSpecs": [{"id": "b57f712e-ee43-4e10-8b36-48a0f6f2e628"}]
  }],
  "includes": {"eventSpecs": [{
    "id": "b57f712e-ee43-4e10-8b36-48a0f6f2e628",
    "name": "Checkout Started",
    "description": "A checkout started",
    "status": "published",
    "version": 3,
    "sourceApplications": [],
    "dataProductId": "dbc68917-3bcb-4640-a165-483de5fc033c",
    "event": {"source": "iglu:com.example/checkout/jsonschema/1-0-0"},
    "entities": {"tracked": [{"source": "iglu:com.example/cart/jsonschema/1-0-0", "minCardinality": 0}], "enriched": []}
  }]}
}`

func writeRefFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func writeRefProject(t *testing.T, root string, checkoutVersion string) (string, string) {
	t.Helper()
	tracking := filepath.Join(root, "tracking")
	dpFile := filepath.Join(tracking, "checkout.yaml")
	writeRefFile(t, dpFile, fmt.Sprintf(refDataProduct, 3))
	writeRefFile(t, filepath.Join(root, "data-structures", "checkout.yaml"), fmt.Sprintf(refDataStructure, "event", "checkout", checkoutVersion))
	writeRefFile(t, filepath.Join(root, "data-structures", "cart.yaml"), fmt.Sprintf(refDataStructure, "entity", "cart", "1-0-0"))
	return tracking, dpFile
}

type noRequestsTransport struct {
	t *testing.T
}

func (n noRequestsTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	n.t.Errorf("expected no request to Console, got %s %s", req.Method, req.URL.Path)
	return nil, errors.New("no requests expected")
}

func Test_ValidateShape_SourceIsAnIgluUriOrARef(t *testing.T) {
	dataProduct := `
apiVersion: v1
resourceType: data-product
resourceName: d066a9a7-e6c4-4d72-9a93-1418746f5279
data:
  name: Data Product number 1
  eventSpecifications:
    - resourceName: e066a9a7-e6c4-4d72-9a93-1418746f5278
      name: event spec 1
      event:
        source: %[1]s
      entities:
        tracked:
          - source: %[1]s
        enriched:
          - source: %[1]s
`
	sourceApp := `
apiVersion: v1
resourceType: source-application
resourceName: 791a4198-e1ca-4fcf-9c1f-bc882830a34f
data:
  name: name
  appIds: []
  entities:
    tracked:
      - source: %[1]s
    enriched:
      - source: %[1]s
`
	dataProductPaths := []string{
		"/data/eventSpecifications/0/event/source",
		"/data/eventSpecifications/0/entities/tracked/0/source",
		"/data/eventSpecifications/0/entities/enriched/0/source",
	}
	sourceAppPaths := []string{"/data/entities/tracked/0/source", "/data/entities/enriched/0/source"}

	cases := []struct {
		name    string
		source  string
		at      string
		message string
	}{
		{"iglu uri", "iglu:io.snowplow/click/jsonschema/1-1-0", "", ""},
		{"ref", "{$ref: ../data-structures/io.snowplow/click.yaml}", "", ""},
		{"not an iglu uri", "io.snowplow/click", "", "does not match pattern"},
		{"number", "5", "", "expected string or object, but got number"},
		{"empty object", "{}", "", "missing properties: '$ref'"},
		{"empty ref", `{$ref: ""}`, "/$ref", "length must be >= 1, but got 0"},
		{"ref is not a string", "{$ref: 5}", "/$ref", "expected string, but got number"},
		{"extra key", "{$ref: ../click.yaml, version: 1-0-0}", "", "additionalProperties 'version' not allowed"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var dp, sa map[string]any
			if err := yaml.Unmarshal([]byte(fmt.Sprintf(dataProduct, c.source)), &dp); err != nil {
				t.Fatal(err)
			}
			if err := yaml.Unmarshal([]byte(fmt.Sprintf(sourceApp, c.source)), &sa); err != nil {
				t.Fatal(err)
			}

			dpResult, dpOk := ValidateDPShape(dp)
			saResult, saOk := ValidateSAShape(sa)

			valid := c.message == ""
			if dpOk != valid || saOk != valid {
				t.Fatalf("expected valid=%v, got data product %v %v, source app %v %v", valid, dpOk, dpResult.ErrorsWithPaths, saOk, saResult.ErrorsWithPaths)
			}
			if valid {
				return
			}
			for _, path := range dataProductPaths {
				assertShapeError(t, dpResult, path+c.at, c.message)
			}
			for _, path := range sourceAppPaths {
				assertShapeError(t, saResult, path+c.at, c.message)
			}
		})
	}
}

func assertShapeError(t *testing.T, result DPValidations, path string, want string) {
	t.Helper()
	for _, got := range result.ErrorsWithPaths[path] {
		if strings.HasPrefix(got, want) {
			return
		}
	}
	t.Errorf("%s: expected error %q, got %v", path, want, result.ErrorsWithPaths)
}

func TestValidateDataProductsWithClient_ResolvesDataStructureRefs(t *testing.T) {
	root := t.TempDir()
	tracking, dpFile := writeRefProject(t, root, "1-0-0")
	var logOutput bytes.Buffer
	ctx := logging.ContextWithLogger(context.Background(), slog.New(slog.NewTextHandler(&logOutput, nil)))
	mockClient := createMockDataProductClient(&MockDataProductRemoteTransport{dataProducts: refRemoteDataProducts})

	err := ValidateDataProductsWithClient(ctx, mockClient, []string{tracking}, tracking, false, false, 1, false)
	if err != nil {
		t.Fatalf("Expected refs to the versions Console has to validate, got: %v\n%s", err, logOutput.String())
	}

	writeRefFile(t, filepath.Join(root, "data-structures", "checkout.yaml"), fmt.Sprintf(refDataStructure, "event", "checkout", "1-0-1"))
	logOutput.Reset()

	err = ValidateDataProductsWithClient(ctx, mockClient, []string{tracking}, tracking, false, false, 1, false)
	if err == nil || !strings.Contains(err.Error(), "validation failed 1 errors") {
		t.Fatalf("Expected a bumped data structure to need an event specification version bump, got: %v", err)
	}
	wantLog := `path=/data/eventSpecifications/0 errors="Checkout Started: version 3 needs a bump\nchanged: event\nexpected version: 4\nrun ` + "`snowplow-cli dp validate --fix`" + ` to update it\n"`
	if !strings.Contains(logOutput.String(), wantLog) {
		t.Errorf("Expected version error in logs\nwant: %s\ngot: %s", wantLog, logOutput.String())
	}

	err = ValidateDataProductsWithClient(ctx, mockClient, []string{tracking}, tracking, false, false, 1, true)
	if err != nil {
		t.Fatalf("Expected --fix to succeed, got: %v", err)
	}
	fixed, err := os.ReadFile(dpFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(fixed) != fmt.Sprintf(refDataProduct, 4) {
		t.Errorf("Expected only the version to change and the refs to stay, got:\n%s", fixed)
	}
}

func TestValidateDataProductsWithClient_ReportsRefProblemsBeforeConsole(t *testing.T) {
	root := t.TempDir()
	tracking, _ := writeRefProject(t, root, "1-0-0")
	if err := os.Remove(filepath.Join(root, "data-structures", "checkout.yaml")); err != nil {
		t.Fatal(err)
	}
	writeRefFile(t, filepath.Join(root, "data-structures", "cart.yaml"), fmt.Sprintf(refDataStructure, "event", "cart", "1-0-0"))
	var logOutput bytes.Buffer
	ctx := logging.ContextWithLogger(context.Background(), slog.New(slog.NewTextHandler(&logOutput, nil)))
	mockClient := createMockDataProductClient(noRequestsTransport{t})

	var err error
	annotations := stdoutInTest(t, func() {
		err = ValidateDataProductsWithClient(ctx, mockClient, []string{tracking}, root, true, false, 1, true)
	})

	if err == nil || err.Error() != "validation failed 2 errors" {
		t.Fatalf("Expected both refs to fail validation, got: %v", err)
	}
	wantLogs := []string{
		`file=tracking/checkout.yaml path=/data/eventSpecifications/0/event/source errors="data structure file ../data-structures/checkout.yaml not found\n"`,
		`file=tracking/checkout.yaml path=/data/eventSpecifications/0/entities/tracked/0/source errors="../data-structures/cart.yaml has schemaType \"event\", but it is used as an entity\n"`,
	}
	for _, want := range wantLogs {
		if !strings.Contains(logOutput.String(), want) {
			t.Errorf("Expected in logs\nwant: %s\ngot: %s", want, logOutput.String())
		}
	}
	wantAnnotations := []string{
		"::error file=tracking/checkout.yaml::/data/eventSpecifications/0/event/source%0Adata structure file ../data-structures/checkout.yaml not found\n",
		"::error file=tracking/checkout.yaml::/data/eventSpecifications/0/entities/tracked/0/source%0A../data-structures/cart.yaml has schemaType \"event\", but it is used as an entity\n",
	}
	for _, want := range wantAnnotations {
		if !strings.Contains(annotations, want) {
			t.Errorf("Expected annotation\nwant: %s\ngot: %s", want, annotations)
		}
	}
}

func setupRefRepo(t *testing.T) (string, string, string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	repo := t.TempDir()
	gitInTest(t, repo, "init", "-q", "-b", "main")
	tracking, dpFile := writeRefProject(t, repo, "1-0-0")
	gitInTest(t, repo, "add", ".")
	gitInTest(t, repo, "commit", "-q", "-m", "base")
	gitInTest(t, repo, "checkout", "-q", "-b", "feature")
	return repo, tracking, dpFile
}

func TestValidateDataProductsAgainstBase_DataStructureRefBump(t *testing.T) {
	repo, tracking, dpFile := setupRefRepo(t)
	var logOutput bytes.Buffer
	ctx := logging.ContextWithLogger(context.Background(), slog.New(slog.NewTextHandler(&logOutput, nil)))

	err := ValidateDataProductsAgainstBase(ctx, []string{tracking}, tracking, false, "main", false)
	if err != nil {
		t.Fatalf("Expected unchanged refs to validate, got: %v", err)
	}

	writeRefFile(t, filepath.Join(repo, "data-structures", "checkout.yaml"), fmt.Sprintf(refDataStructure, "event", "checkout", "1-0-1"))

	err = ValidateDataProductsAgainstBase(ctx, []string{tracking}, tracking, false, "main", false)
	if err == nil || !strings.Contains(err.Error(), "validation failed 1 errors") {
		t.Fatalf("Expected a bumped data structure to need an event specification version bump, got: %v", err)
	}
	wantLog := `path=/data/eventSpecifications/0 errors="Checkout Started: version 3 needs a bump\nchanged: event\nexpected version: 4\nrun ` + "`snowplow-cli dp validate offline --base-ref main --fix`" + ` to update it\n"`
	if !strings.Contains(logOutput.String(), wantLog) {
		t.Errorf("Expected version error in logs\nwant: %s\ngot: %s", wantLog, logOutput.String())
	}

	err = ValidateDataProductsAgainstBase(ctx, []string{tracking}, tracking, false, "main", true)
	if err != nil {
		t.Fatalf("Expected --fix to succeed, got: %v", err)
	}
	fixed, err := os.ReadFile(dpFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(fixed) != fmt.Sprintf(refDataProduct, 4) {
		t.Errorf("Expected only the version to change and the refs to stay, got:\n%s", fixed)
	}

	err = ValidateDataProductsAgainstBase(ctx, []string{tracking}, tracking, false, "main", false)
	if err != nil {
		t.Errorf("Expected validate to pass after --fix, got: %v", err)
	}
}

func TestValidateDataProductsAgainstBase_ReportsRefProblems(t *testing.T) {
	repo, tracking, _ := setupRefRepo(t)
	if err := os.Remove(filepath.Join(repo, "data-structures", "cart.yaml")); err != nil {
		t.Fatal(err)
	}
	var logOutput bytes.Buffer
	ctx := logging.ContextWithLogger(context.Background(), slog.New(slog.NewTextHandler(&logOutput, nil)))

	var err error
	annotations := stdoutInTest(t, func() {
		err = ValidateDataProductsAgainstBase(ctx, []string{tracking}, repo, true, "main", false)
	})

	if err == nil || err.Error() != "validation failed 1 errors" {
		t.Fatalf("Expected the missing data structure to fail validation, got: %v", err)
	}
	wantLog := `file=tracking/checkout.yaml path=/data/eventSpecifications/0/entities/tracked/0/source errors="data structure file ../data-structures/cart.yaml not found\n"`
	if !strings.Contains(logOutput.String(), wantLog) {
		t.Errorf("Expected in logs\nwant: %s\ngot: %s", wantLog, logOutput.String())
	}
	wantAnnotation := "::error file=tracking/checkout.yaml::/data/eventSpecifications/0/entities/tracked/0/source%0Adata structure file ../data-structures/cart.yaml not found\n"
	if annotations != wantAnnotation {
		t.Errorf("Expected annotation\nwant: %s\ngot: %s", wantAnnotation, annotations)
	}
}
