/*
Copyright (c) 2013-present Snowplow Analytics Ltd.
All rights reserved.
This software is made available by Snowplow Analytics, Ltd.,
under the terms of the Snowplow Limited Use License Agreement, Version 1.0
located at https://docs.snowplow.io/limited-use-license-1.0
BY INSTALLING, DOWNLOADING, ACCESSING, USING OR DISTRIBUTING ANY PORTION
OF THE SOFTWARE, YOU AGREE TO THE TERMS OF SUCH LICENSE AGREEMENT.
*/

package console

import (
	"errors"
	"slices"
	"sort"
	"testing"
)

func Test_IsDeployed_Iglu(t *testing.T) {
	uri := "iglu:vendor/name/format/version"

	mock := &SchemaDeployCheckProvider{
		[]string{uri},
		[]ListResponse{},
		func(h string) ([]Deployment, error) {
			return nil, nil
		},
	}

	found, _, _ := mock.IsDSDeployed(uri)

	if !found {
		t.Fatal("!found")
	}
}

func Test_IsDeployed_BuiltIn(t *testing.T) {
	uri := "iglu:com.snowplowanalytics.snowplow/page_view/jsonschema/1-0-0"

	mock := &SchemaDeployCheckProvider{
		[]string{},
		[]ListResponse{},
		func(h string) ([]Deployment, error) {
			return nil, nil
		},
	}

	found, _, _ := mock.IsDSDeployed(uri)

	if !found {
		t.Fatal("!found")
	}
}

func Test_IsDeployed_ConsoleLucky(t *testing.T) {
	uri := "iglu:vendor/name/format/1-0-0"

	mock := &SchemaDeployCheckProvider{
		[]string{},
		[]ListResponse{{
			Hash:        "hash",
			Vendor:      "vendor",
			Name:        "name",
			Format:      "format",
			Deployments: []Deployment{{"1-0-0", DEV, ""}},
		}},
		func(h string) ([]Deployment, error) {
			return nil, nil
		},
	}

	found, _, _ := mock.IsDSDeployed(uri)

	if !found {
		t.Fatal("!found")
	}
}

func Test_IsDeployed_ConsoleUnLucky(t *testing.T) {
	uri := "iglu:vendor/name/format/1-0-0"

	mock := &SchemaDeployCheckProvider{
		[]string{},
		[]ListResponse{{
			Hash:        "hash",
			Vendor:      "vendor",
			Name:        "name",
			Format:      "format",
			Deployments: []Deployment{},
		}},
		func(h string) ([]Deployment, error) {
			return []Deployment{{"1-0-0", DEV, ""}}, nil
		},
	}

	found, _, _ := mock.IsDSDeployed(uri)

	if !found {
		t.Fatal("!found")
	}
}

func Test_IsDeployed_ConsoleAlternatives(t *testing.T) {
	uri := "iglu:vendor/name/format/1-0-10"

	mock := &SchemaDeployCheckProvider{
		[]string{},
		[]ListResponse{{
			Hash:        "hash",
			Vendor:      "vendor",
			Name:        "name",
			Format:      "format",
			Deployments: []Deployment{},
		}},
		func(h string) ([]Deployment, error) {
			return []Deployment{{"2-0-0", DEV, ""}, {"1-0-0", DEV, ""}}, nil
		},
	}

	found, alts, _ := mock.IsDSDeployed(uri)

	if found {
		t.Fatal("!!found")
	}

	expected := []string{"2-0-0", "1-0-0"}
	sort.Strings(expected)
	sort.Strings(alts)

	if !slices.Equal(expected, alts) {
		t.Fatal("bad alternatives", expected, alts)
	}
}

func Test_IsDeployed_ConsoleAlternativesFail(t *testing.T) {
	uri := "iglu:vendor/name/format/1-0-10"

	mock := &SchemaDeployCheckProvider{
		[]string{},
		[]ListResponse{{
			Hash:        "hash",
			Vendor:      "vendor",
			Name:        "name",
			Format:      "format",
			Deployments: []Deployment{},
		}},
		func(h string) ([]Deployment, error) {
			return nil, errors.New("fail")
		},
	}

	_, _, err := mock.IsDSDeployed(uri)

	if err == nil || err.Error() != "fail" {
		t.Fatal("should have errored")
	}
}

func Test_IsDeployed_ConsoleAlternativesWithoutRequestedVersion(t *testing.T) {
	uri := "iglu:vendor/name/format/1-0-10"

	mock := &SchemaDeployCheckProvider{
		[]string{},
		[]ListResponse{{
			Hash:        "hash",
			Vendor:      "vendor",
			Name:        "name",
			Format:      "format",
			Deployments: []Deployment{},
		}},
		func(h string) ([]Deployment, error) {
			return []Deployment{{"1-0-10", VALIDATED, ""}, {"1-0-0", DEV, ""}}, nil
		},
	}

	found, alts, _ := mock.IsDSDeployed(uri)

	if found {
		t.Fatal("!!found")
	}

	if !slices.Equal([]string{"1-0-0"}, alts) {
		t.Fatal("bad alternatives", alts)
	}
}

func Test_IsDeployed_ConsolePartialMatchIsNotDeployed(t *testing.T) {
	uri := "iglu:vendor/name/format/1-0-0"
	deployed := []Deployment{{"1-0-0", DEV, ""}}

	for _, ds := range []ListResponse{
		{Hash: "hash", Vendor: "vendor", Name: "other", Format: "other", Deployments: deployed},
		{Hash: "hash", Vendor: "other", Name: "name", Format: "other", Deployments: deployed},
		{Hash: "hash", Vendor: "other", Name: "other", Format: "format", Deployments: deployed},
		{Hash: "hash", Vendor: "vendor", Name: "name", Format: "other", Deployments: deployed},
		{Hash: "hash", Vendor: "other", Name: "name", Format: "format", Deployments: deployed},
	} {
		mock := &SchemaDeployCheckProvider{
			[]string{},
			[]ListResponse{ds},
			func(h string) ([]Deployment, error) {
				return deployed, nil
			},
		}

		found, alternatives, err := mock.IsDSDeployed(uri)
		if found || len(alternatives) != 0 || err != nil {
			t.Errorf("%s/%s/%s: got found %t alternatives %v err %v, want not found", ds.Vendor, ds.Name, ds.Format, found, alternatives, err)
		}
	}
}

func Test_IsDSDeployedToProd(t *testing.T) {
	uri := "iglu:vendor/name/jsonschema/1-0-1"
	listed := ListResponse{Hash: "hash", Vendor: "vendor", Name: "name", Format: "jsonschema"}
	cases := []struct {
		name        string
		iglu        []string
		latest      []Deployment
		history     []Deployment
		historyErr  error
		wantProd    bool
		wantAnyEnv  bool
		wantProdErr bool
	}{
		{name: "on prod in the listing", latest: []Deployment{{Version: "1-0-1", Env: PROD}}, wantProd: true, wantAnyEnv: true},
		{name: "on dev only", latest: []Deployment{{Version: "1-0-1", Env: DEV}}, history: []Deployment{{Version: "1-0-1", Env: DEV}}, wantAnyEnv: true},
		{name: "on prod in the history", latest: []Deployment{{Version: "1-0-2", Env: PROD}}, history: []Deployment{{Version: "1-0-1", Env: PROD}}, wantProd: true, wantAnyEnv: true},
		{name: "only validated", latest: []Deployment{{Version: "1-0-1", Env: VALIDATED}}, history: []Deployment{{Version: "1-0-1", Env: VALIDATED}}},
		{name: "another version on prod", latest: []Deployment{{Version: "1-0-0", Env: PROD}}, history: []Deployment{{Version: "1-0-0", Env: PROD}}},
		{name: "on iglu central", iglu: []string{uri}, wantProd: true, wantAnyEnv: true},
		{name: "history cannot be read", latest: []Deployment{{Version: "1-0-0", Env: PROD}}, historyErr: errors.New("no history"), wantProdErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ds := listed
			ds.Deployments = c.latest
			checker := SchemaDeployCheckProvider{c.iglu, []ListResponse{ds}, func(hash string) ([]Deployment, error) {
				if hash != "hash" {
					t.Errorf("unexpected hash %s", hash)
				}
				return c.history, c.historyErr
			}}

			onProd, err := checker.IsDSDeployedToProd(uri)
			if onProd != c.wantProd || (err != nil) != c.wantProdErr {
				t.Errorf("IsDSDeployedToProd = %v %v, want %v, error %v", onProd, err, c.wantProd, c.wantProdErr)
			}
			inAnyEnv, _, _ := checker.IsDSDeployed(uri)
			if inAnyEnv != c.wantAnyEnv {
				t.Errorf("IsDSDeployed = %v, want %v", inAnyEnv, c.wantAnyEnv)
			}
		})
	}
}

func Test_DeployedContentHash(t *testing.T) {
	listed := ListResponse{Hash: "hash", Vendor: "vendor", Name: "name", Format: "jsonschema", Deployments: []Deployment{
		{Version: "1-0-2", Env: DEV, ContentHash: "latest-dev"},
		{Version: "1-0-1", Env: PROD, ContentHash: "latest-prod"},
	}}
	history := []Deployment{
		{Version: "1-0-1", Env: DEV, ContentHash: "older-dev"},
		{Version: "1-0-0", Env: PROD, ContentHash: "older-prod"},
	}
	cases := []struct {
		name       string
		uri        string
		env        DataStructureEnv
		historyErr error
		wantHash   string
		wantFound  bool
		wantErr    bool
		wantReads  int
	}{
		{name: "latest on dev", uri: "iglu:vendor/name/jsonschema/1-0-2", env: DEV, wantHash: "latest-dev", wantFound: true},
		{name: "latest on prod", uri: "iglu:vendor/name/jsonschema/1-0-1", env: PROD, wantHash: "latest-prod", wantFound: true},
		{name: "older on dev", uri: "iglu:vendor/name/jsonschema/1-0-1", env: DEV, wantHash: "older-dev", wantFound: true, wantReads: 1},
		{name: "older on prod", uri: "iglu:vendor/name/jsonschema/1-0-0", env: PROD, wantHash: "older-prod", wantFound: true, wantReads: 1},
		{name: "a version that is only on the other environment", uri: "iglu:vendor/name/jsonschema/1-0-2", env: PROD, wantReads: 1},
		{name: "a version that was never published", uri: "iglu:vendor/name/jsonschema/2-0-0", env: DEV, wantReads: 1},
		{name: "another name", uri: "iglu:vendor/other/jsonschema/1-0-2", env: DEV},
		{name: "another vendor", uri: "iglu:other/name/jsonschema/1-0-2", env: DEV},
		{name: "another format", uri: "iglu:vendor/name/avro/1-0-2", env: DEV},
		{name: "not an iglu uri", uri: "vendor/name/1-0-2", env: DEV, wantErr: true},
		{name: "history cannot be read", uri: "iglu:vendor/name/jsonschema/1-0-1", env: DEV, historyErr: errors.New("no history"), wantErr: true, wantReads: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			reads := 0
			unrelated := ListResponse{Hash: "unrelated", Vendor: "vendor", Name: "unrelated", Format: "jsonschema", Deployments: listed.Deployments}
			checker := SchemaDeployCheckProvider{nil, []ListResponse{unrelated, listed}, func(hash string) ([]Deployment, error) {
				reads++
				return history, c.historyErr
			}}

			hash, found, err := checker.DeployedContentHash(c.uri, c.env)

			if hash != c.wantHash || found != c.wantFound || (err != nil) != c.wantErr || reads != c.wantReads {
				t.Errorf("got %q %v %v after %d history reads, want %q %v error %v after %d", hash, found, err, reads, c.wantHash, c.wantFound, c.wantErr, c.wantReads)
			}
		})
	}
}

func Test_IsOnIgluCentral(t *testing.T) {
	checker := SchemaDeployCheckProvider{[]string{"iglu:com.acme/click/jsonschema/1-0-0"}, nil, nil}
	cases := map[string]bool{
		"iglu:com.acme/click/jsonschema/1-0-0":                           true,
		"iglu:com.acme/click/jsonschema/1-0-1":                           false,
		"iglu:com.snowplowanalytics.snowplow/page_view/jsonschema/1-0-0": true,
	}
	for uri, want := range cases {
		if got := checker.IsOnIgluCentral(uri); got != want {
			t.Errorf("IsOnIgluCentral(%s) = %v, want %v", uri, got, want)
		}
	}
}
