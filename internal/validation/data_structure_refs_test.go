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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/snowplow/snowplow-cli/internal/console"
	"github.com/snowplow/snowplow-cli/internal/download"
	"github.com/snowplow/snowplow-cli/internal/logging"
	"github.com/snowplow/snowplow-cli/internal/model"
	"github.com/snowplow/snowplow-cli/internal/release"
	"github.com/snowplow/snowplow-cli/internal/util"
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

const unpublishedRefsDataProduct = `apiVersion: v1
resourceType: data-product
resourceName: dbc68917-3bcb-4640-a165-483de5fc033c
data:
  name: checkout
  sourceApplications: []
  eventSpecifications:
    - resourceName: b57f712e-ee43-4e10-8b36-48a0f6f2e628
      name: Checkout Started
      event:
        source:
          $ref: ../data-structures/checkout.yaml
        schema: {type: object, additionalProperties: false, properties: {step: {enum: [start]}}}
      entities:
        tracked:
          - source:
              $ref: ../data-structures/cart.yaml
            schema: {type: object, additionalProperties: false, properties: {size: {type: integer}}}
          - source: iglu:com.example/user/jsonschema/1-0-0
            schema: {type: object, additionalProperties: false, properties: {id: {type: string}}}
        enriched: []
`

const unpublishedRefSourceApp = `apiVersion: v1
resourceType: source-application
resourceName: 791a4198-e1ca-4fcf-9c1f-bc882830a34f
data:
  name: web
  appIds: [web]
  entities:
    tracked:
      - source: %s
    enriched: []
`

type compatRecordingTransport struct {
	MockDataProductRemoteTransport

	compatBodies []string
}

func (m *compatRecordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if strings.Contains(req.URL.Path, "/event-specs/v1/compatibility") {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		m.compatBodies = append(m.compatBodies, string(body))
	}
	return m.MockDataProductRemoteTransport.RoundTrip(req)
}

func TestValidateDataProductsWithClient_ChecksRulesAgainstUnpublishedLocalDataStructures(t *testing.T) {
	root := t.TempDir()
	tracking, dpFile := writeRefProject(t, root, "1-0-1")
	writeRefFile(t, dpFile, unpublishedRefsDataProduct)
	var logOutput bytes.Buffer
	ctx := logging.ContextWithLogger(context.Background(), slog.New(slog.NewTextHandler(&logOutput, nil)))
	transport := &compatRecordingTransport{}
	transport.dataProducts = `{"data": [], "includes": {"eventSpecs": []}}`

	err := ValidateDataProductsWithClient(ctx, createMockDataProductClient(transport), []string{tracking}, tracking, false, false, 1, false)
	if err != nil {
		t.Fatalf("Expected rules on unpublished local data structures to validate, got: %v\n%s", err, logOutput.String())
	}

	if len(transport.compatBodies) != 1 {
		t.Fatalf("Expected one compatibility request, got %v", transport.compatBodies)
	}
	var sent struct {
		Spec struct {
			Event struct {
				Source string `json:"source"`
			} `json:"event"`
		} `json:"spec"`
		SourceSchemas []struct {
			Schema string `json:"$schema"`
			Self   struct {
				Vendor  string `json:"vendor"`
				Name    string `json:"name"`
				Format  string `json:"format"`
				Version string `json:"version"`
			} `json:"self"`
			Type string `json:"type"`
		} `json:"sourceSchemas"`
	}
	if err := json.Unmarshal([]byte(transport.compatBodies[0]), &sent); err != nil {
		t.Fatal(err)
	}
	if sent.Spec.Event.Source != "iglu:com.example/checkout/jsonschema/1-0-1" {
		t.Errorf("Expected the event source from the local file, got %s", sent.Spec.Event.Source)
	}
	var names []string
	for _, schema := range sent.SourceSchemas {
		if schema.Schema == "" || schema.Self.Vendor != "com.example" || schema.Self.Format != "jsonschema" || schema.Type != "object" {
			t.Errorf("Expected the whole data of the local file, got %+v", schema)
		}
		names = append(names, schema.Self.Name+"/"+schema.Self.Version)
	}
	if strings.Join(names, " ") != "checkout/1-0-1 cart/1-0-0" {
		t.Errorf("Expected only the schemas of the referenced files, event first, got %v", names)
	}
}

func TestValidateDataProductsWithClient_SourceAppEntityFromUnpublishedLocalDataStructure(t *testing.T) {
	cases := []struct {
		name   string
		source string
		log    string
	}{
		{"ref to a local file", "{$ref: ../data-structures/cart.yaml}", ""},
		{"iglu uri Console does not know, next to a tracking plan that references its file", "iglu:com.example/cart/jsonschema/1-0-0", `path=/data/entities/tracked/0/source errors="could not find deployment of iglu:com.example/cart/jsonschema/1-0-0\n"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			tracking, dpFile := writeRefProject(t, root, "1-0-0")
			writeRefFile(t, dpFile, fmt.Sprintf(refDataProduct, 0))
			writeRefFile(t, filepath.Join(tracking, "web.yaml"), fmt.Sprintf(unpublishedRefSourceApp, c.source))
			var logOutput bytes.Buffer
			ctx := logging.ContextWithLogger(context.Background(), slog.New(slog.NewTextHandler(&logOutput, nil)))
			mockClient := createMockDataProductClient(&MockDataProductSuccessTransport{})

			err := ValidateDataProductsWithClient(ctx, mockClient, []string{tracking}, tracking, false, false, 1, false)

			if c.log == "" {
				if err != nil {
					t.Fatalf("Expected a source app entity from a local file to validate, got: %v\n%s", err, logOutput.String())
				}
				return
			}
			if err == nil || err.Error() != "validation failed 1 errors" || !strings.Contains(logOutput.String(), c.log) {
				t.Fatalf("Expected %s, got: %v\n%s", c.log, err, logOutput.String())
			}
		})
	}
}

func TestSyncWorkflow_StoppedByUnpublishedLocalDataStructureBeforeWriting(t *testing.T) {
	root := t.TempDir()
	tracking, dpFile := writeRefProject(t, root, "1-0-0")
	writeRefFile(t, dpFile, fmt.Sprintf(refDataProduct, 0))
	writeRefFile(t, filepath.Join(tracking, "web.yaml"), fmt.Sprintf(unpublishedRefSourceApp, "{$ref: ../data-structures/cart.yaml}"))
	var logOutput bytes.Buffer
	ctx := logging.ContextWithLogger(context.Background(), slog.New(slog.NewTextHandler(&logOutput, nil)))
	transport := &MockDataProductRecordingTransport{}
	transport.dataProducts = `{"data": [], "includes": {"eventSpecs": []}}`
	mockClient := createMockDataProductClient(transport)

	files, localByFile, err := ReadResourcesResolvingDataStructureRefs(ctx, []string{tracking}, tracking, false)
	if err != nil || len(localByFile) != 2 {
		t.Fatalf("expected both files to reference local data structures, got %v %v", localByFile, err)
	}
	changes, err := release.FindChanges(ctx, mockClient, files)
	if err != nil {
		t.Fatal(err)
	}

	err = Validate(ctx, mockClient, files, nil, []string{tracking}, tracking, false, false, changes.IdToFileName, changes.VersionMismatches, 1)

	want := `path=/data/entities/tracked/0/source errors="could not find deployment of iglu:com.example/cart/jsonschema/1-0-0\n"`
	if err == nil || err.Error() != "validation failed 1 errors" || !strings.Contains(logOutput.String(), want) {
		t.Fatalf("Expected the validation step of sync to ask Console about a referenced data structure, got: %v\n%s", err, logOutput.String())
	}
	if len(transport.writes) != 0 {
		t.Errorf("Expected nothing written before the validation step fails, got: %v", transport.writes)
	}
}

func Test_localSourceSchemas(t *testing.T) {
	rules := map[string]any{"type": "object"}
	click := map[string]any{"self": "click"}
	cart := map[string]any{"self": "cart"}
	user := map[string]any{"self": "user"}
	referenced := func(uri string, data map[string]any) util.LocalDataStructure {
		return util.LocalDataStructure{Uri: uri, DataStructure: model.DataStructure{Data: data}}
	}
	local := util.LocalDataStructures{
		"/data/eventSpecifications/2/event/source":               referenced("iglu:com.acme/click/jsonschema/1-0-0", click),
		"/data/eventSpecifications/2/entities/tracked/0/source":  referenced("iglu:com.acme/cart/jsonschema/1-0-0", cart),
		"/data/eventSpecifications/2/entities/tracked/1/source":  referenced("iglu:com.acme/geo/jsonschema/1-0-0", map[string]any{"self": "geo"}),
		"/data/eventSpecifications/2/entities/tracked/3/source":  referenced("iglu:com.acme/cart/jsonschema/1-0-0", cart),
		"/data/eventSpecifications/2/entities/enriched/0/source": referenced("iglu:com.acme/user/jsonschema/1-0-0", user),
		"/data/eventSpecifications/2/entities/enriched/1/source": referenced("iglu:com.acme/device/jsonschema/1-0-0", map[string]any{"self": "device"}),
		"/data/eventSpecifications/3/event/source":               referenced("iglu:com.acme/view/jsonschema/1-0-0", map[string]any{"self": "view"}),
	}
	spec := model.EventSpec{
		Event: model.SchemaRef{Source: "iglu:com.acme/click/jsonschema/1-0-0", Schema: rules},
		Entities: model.EntitiesDef{
			Tracked: []model.SchemaRef{
				{Source: "iglu:com.acme/cart/jsonschema/1-0-0", Schema: rules},
				{Source: "iglu:com.acme/geo/jsonschema/1-0-0"},
				{Source: "iglu:com.acme/other/jsonschema/1-0-0", Schema: rules},
				{Source: "iglu:com.acme/cart/jsonschema/1-0-0", Schema: rules},
			},
			Enriched: []model.SchemaRef{{Source: "iglu:com.acme/user/jsonschema/1-0-0", Schema: rules}, {Source: "iglu:com.acme/device/jsonschema/1-0-0"}},
		},
	}

	got := localSourceSchemas(2, spec, local)
	if !reflect.DeepEqual(got, []map[string]any{click, cart, user}) {
		t.Errorf("expected each local schema that has rules once, the event first, got %v", got)
	}

	literal := localSourceSchemas(1, spec, local)
	if len(literal) != 0 {
		t.Errorf("expected no schemas for another event specification with the same sources, got %v", literal)
	}

	spec.Event.Schema = nil
	withoutEventRules := localSourceSchemas(2, spec, local)
	if !reflect.DeepEqual(withoutEventRules, []map[string]any{cart, user}) {
		t.Errorf("expected no schema for an event without rules, got %v", withoutEventRules)
	}
}

type deployCheckerInTest struct {
	asked []string
}

func (d *deployCheckerInTest) IsDSDeployed(uri string) (bool, []string, error) {
	d.asked = append(d.asked, uri)
	return false, nil, nil
}

func Test_ValidateSAEntitiesSchemaDeployed_AsksConsoleOnlyAboutSourcesThatAreNotLocal(t *testing.T) {
	cart := model.SchemaRef{Source: "iglu:com.acme/cart/jsonschema/1-0-0"}
	sa := model.SourceApp{Data: model.SourceAppData{Entities: &model.EntitiesDef{
		Tracked:  []model.SchemaRef{cart, cart},
		Enriched: []model.SchemaRef{cart, cart},
	}}}
	local := util.LocalDataStructures{
		"/data/entities/tracked/0/source":  {Uri: cart.Source},
		"/data/entities/enriched/1/source": {Uri: cart.Source},
	}
	remote := &deployCheckerInTest{}

	result := ValidateSAEntitiesSchemaDeployed(remote, sa, local)

	want := map[string][]string{
		"/data/entities/tracked/1/source":  {"could not find deployment of iglu:com.acme/cart/jsonschema/1-0-0"},
		"/data/entities/enriched/0/source": {"could not find deployment of iglu:com.acme/cart/jsonschema/1-0-0"},
	}
	if !reflect.DeepEqual(result.ErrorsWithPaths, want) || len(remote.asked) != 2 {
		t.Errorf("expected Console to be asked about the two sources written as iglu uris\nwant: %v\ngot:  %v, asked %v", want, result.ErrorsWithPaths, remote.asked)
	}
}

func Test_NewDPLookup_ChecksFilesWithLocalDataStructuresEvenWhenUnchanged(t *testing.T) {
	withIgluUris := strings.NewReplacer(
		"source:\n          $ref: ../data-structures/checkout.yaml", "source: iglu:com.example/checkout/jsonschema/1-0-1",
		"source:\n              $ref: ../data-structures/cart.yaml", "source: iglu:com.example/cart/jsonschema/1-0-0",
	).Replace(unpublishedRefsDataProduct)
	plan := func(name string) map[string]any {
		var dp map[string]any
		err := yaml.Unmarshal([]byte(strings.Replace(withIgluUris, "name: checkout", "name: "+name, 1)), &dp)
		if err != nil {
			t.Fatal(err)
		}
		return dp
	}
	files := map[string]map[string]any{"/t/local.yaml": plan("local"), "/t/literal.yaml": plan("literal")}
	checkout := map[string]any{"self": "checkout"}
	localByFile := map[string]util.LocalDataStructures{
		"/t/local.yaml": {"/data/eventSpecifications/0/event/source": {Uri: "iglu:com.example/checkout/jsonschema/1-0-1", DataStructure: model.DataStructure{Data: checkout}}},
	}
	var sent [][]map[string]any
	cc := func(event console.CompatCheckable, entities []console.CompatCheckable, sourceSchemas []map[string]any) (*console.CompatResult, error) {
		sent = append(sent, sourceSchemas)
		return &console.CompatResult{}, nil
	}

	_, err := NewDPLookup(cc, nil, files, map[string]string{}, false, 1, localByFile)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(sent, [][]map[string]any{{checkout}}) {
		t.Errorf("expected only the unchanged file with a local data structure to be checked, with its schema, got %v", sent)
	}
}

func TestValidateDataProductsWithClient_FixStillReportsWhatItCannotFix(t *testing.T) {
	root := t.TempDir()
	tracking, dpFile := writeRefProject(t, root, "1-0-1")
	writeRefFile(t, filepath.Join(tracking, "web.yaml"), fmt.Sprintf(unpublishedRefSourceApp, "iglu:com.example/user/jsonschema/1-0-0"))
	var logOutput bytes.Buffer
	ctx := logging.ContextWithLogger(context.Background(), slog.New(slog.NewTextHandler(&logOutput, nil)))
	mockClient := createMockDataProductClient(&MockDataProductRemoteTransport{dataProducts: refRemoteDataProducts})

	err := ValidateDataProductsWithClient(ctx, mockClient, []string{tracking}, tracking, false, false, 1, true)

	if err == nil || err.Error() != "validation failed 1 errors" || !strings.Contains(logOutput.String(), "could not find deployment of iglu:com.example/user/jsonschema/1-0-0") {
		t.Fatalf("Expected the source app error to remain after --fix, got: %v\n%s", err, logOutput.String())
	}
	fixed, err := os.ReadFile(dpFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(fixed) != fmt.Sprintf(refDataProduct, 4) {
		t.Errorf("Expected the version to be fixed, got:\n%s", fixed)
	}
}

type dataStructuresTransport struct {
	MockDataProductRemoteTransport
}

const downloadableDataStructures = `[
  {"hash": "hash-checkout", "vendor": "com.example", "name": "checkout", "format": "jsonschema", "meta": {"hidden": false, "schemaType": "event", "customData": {}}, "deployments": [{"version": "1-0-0", "env": "DEV", "contentHash": "a"}]},
  {"hash": "hash-cart", "vendor": "com.example", "name": "cart", "format": "jsonschema", "meta": {"hidden": false, "schemaType": "entity", "customData": {}}, "deployments": [{"version": "1-0-1", "env": "DEV", "contentHash": "b"}]}
]`

const downloadableSchemas = `[
  {"$schema": "http://iglucentral.com/schemas/com.snowplowanalytics.self-desc/schema/jsonschema/1-0-0#", "self": {"vendor": "com.example", "name": "checkout", "format": "jsonschema", "version": "1-0-0"}, "type": "object", "properties": {"a": {"type": "string"}}},
  {"$schema": "http://iglucentral.com/schemas/com.snowplowanalytics.self-desc/schema/jsonschema/1-0-0#", "self": {"vendor": "com.example", "name": "cart", "format": "jsonschema", "version": "1-0-1"}, "type": "object", "properties": {}}
]`

func (m *dataStructuresTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	respond := func(body string) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	}
	switch {
	case req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/data-structures/v1/schemas/versions"):
		return respond(downloadableSchemas)
	case req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/data-structures/v1"):
		return respond(downloadableDataStructures)
	}
	return m.MockDataProductRemoteTransport.RoundTrip(req)
}

func TestDownload_RefersToDownloadedDataStructuresAndValidates(t *testing.T) {
	for _, ext := range []string{"yaml", "json"} {
		t.Run(ext, func(t *testing.T) {
			root := t.TempDir()
			tracking := filepath.Join(root, "data-products")
			var logOutput bytes.Buffer
			ctx := logging.ContextWithLogger(context.Background(), slog.New(slog.NewTextHandler(&logOutput, nil)))
			transport := &dataStructuresTransport{}
			transport.dataProducts = versionRemoteDataProducts
			mockClient := createMockDataProductClient(transport)
			files := util.Files{
				DataProductsLocation:   tracking,
				SourceAppsLocation:     "source-apps",
				ExtentionPreference:    ext,
				ImagesLocation:         "images",
				DataStructuresLocation: filepath.Join(root, "data-structures"),
			}

			err := download.DownloadDataProductsAndRelatedResources(files, ctx, mockClient, false, true)
			if err != nil {
				t.Fatalf("download failed: %v", err)
			}

			for _, name := range []string{"checkout", "cart"} {
				if _, err := os.Stat(filepath.Join(root, "data-structures", "com.example", name+"."+ext)); err != nil {
					t.Errorf("expected the data structure %s to be downloaded: %v", name, err)
				}
			}
			written, err := os.ReadFile(filepath.Join(tracking, "checkout."+ext))
			if err != nil {
				t.Fatal(err)
			}
			wantRef := "source:\n                $ref: ../data-structures/com.example/checkout.yaml\n"
			wantUri := "- source: iglu:com.example/cart/jsonschema/1-0-0\n"
			if ext == "json" {
				wantRef = `"source": {` + "\n            " + `"$ref": "../data-structures/com.example/checkout.json"` + "\n          }"
				wantUri = `"source": "iglu:com.example/cart/jsonschema/1-0-0"`
			}
			if !strings.Contains(string(written), wantRef) || !strings.Contains(string(written), wantUri) {
				t.Errorf("expected a ref to the downloaded version and an iglu uri for another version, got:\n%s", written)
			}

			err = ValidateDataProductsWithClient(ctx, mockClient, []string{tracking}, tracking, false, false, 1, false)
			if err != nil {
				t.Errorf("Expected a download with refs to validate, got: %v\n%s", err, logOutput.String())
			}
		})
	}
}
