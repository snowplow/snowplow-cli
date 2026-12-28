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
