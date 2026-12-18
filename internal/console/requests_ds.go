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
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	kjson "k8s.io/apimachinery/pkg/util/json"

	"github.com/snowplow/snowplow-cli/internal/model"
)

type msgResponse struct {
	Message string `json:"message" yaml:"message"`
}

type pubResponse struct {
	msgResponse

	Success  bool     `json:"success"  yaml:"success"`
	Errors   []string `json:"errors"   yaml:"errors"`
	Warnings []string `json:"warnings" yaml:"warnings"`
	Info     []string `json:"info"     yaml:"info"`
}

type pubError struct {
	Messages []string `json:"messages" yaml:"messages"`
}

type PublishResponse = pubResponse
type ValidateResponse struct {
	pubResponse

	Valid bool `json:"valid" yaml:"valid"`
}

type PublishError = pubError

func (e *pubError) Error() string {
	return strings.Join(e.Messages, "\n")
}

type DataStructureEnv string

const (
	DEV       DataStructureEnv = "DEV"
	PROD      DataStructureEnv = "PROD"
	VALIDATED DataStructureEnv = "VALIDATED"
)

type publishRequest struct {
	Format  string           `json:"format"`
	Message string           `json:"message"`
	Name    string           `json:"name"`
	Source  DataStructureEnv `json:"source"`
	Target  DataStructureEnv `json:"target"`
	Vendor  string           `json:"vendor"`
	Version string           `json:"version"`
}

type fullMeta struct {
	Hidden      *bool              `json:"hidden,omitempty"`
	SchemaType  string             `json:"schemaType,omitempty"`
	CustomData  *map[string]string `json:"customData,omitempty"`
	LockStatus  string             `json:"lockStatus,omitempty"`
	ManagedFrom string             `json:"managedFrom,omitempty"`
}

func Validate(cnx context.Context, client *ApiClient, ds model.DataStructure) (*ValidateResponse, error) {
	body, err := json.Marshal(ds)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(cnx, http.MethodPost, client.BaseUrl+"/data-structures/v1/validation-requests", bytes.NewBuffer(body))
	if err != nil {
		return nil, err
	}

	addStandardHeaders(req, client)
	resp, err := client.Http.Do(req)
	if err != nil {
		return nil, err
	}
	rbody, err := io.ReadAll(resp.Body)
	defer closeBody(cnx, resp.Body)
	if err != nil {
		return nil, err
	}

	var vresp ValidateResponse
	err = kjson.Unmarshal(rbody, &vresp)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusCreated {
		return nil, errors.New(vresp.Message)
	}

	vresp.Valid = vresp.Success

	return &vresp, nil
}

func PublishDev(cnx context.Context, client *ApiClient, ds model.DataStructure, isPatch bool, managedFrom string) (*PublishResponse, error) {
	// during first creation we have to publish first, otherwise metatdata patch fails with 404
	res, err := publish(cnx, client, VALIDATED, DEV, ds, isPatch)
	if err != nil {
		return nil, err
	}
	err = metadataLock(cnx, client, &ds, managedFrom)
	if err != nil {
		return nil, err
	}
	return res, nil
}

func PublishProd(cnx context.Context, client *ApiClient, ds model.DataStructure, managedFrom string) (*PublishResponse, error) {
	err := metadataLock(cnx, client, &ds, managedFrom)
	if err != nil {
		return nil, err
	}
	return publish(cnx, client, DEV, PROD, ds, false)
}

func publish(cnx context.Context, client *ApiClient, from DataStructureEnv, to DataStructureEnv, ds model.DataStructure, isPatch bool) (*PublishResponse, error) {
	dsData, err := ds.ParseData()
	if err != nil {
		return nil, err
	}

	pr := &publishRequest{
		Message: "",
		Source:  from,
		Target:  to,
		Vendor:  dsData.Self.Vendor,
		Name:    dsData.Self.Name,
		Format:  dsData.Self.Format,
		Version: dsData.Self.Version,
	}

	body, err := json.Marshal(pr)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(cnx, http.MethodPost, client.BaseUrl+"/data-structures/v1/deployment-requests", bytes.NewBuffer(body))
	if err != nil {
		return nil, err
	}

	addStandardHeaders(req, client)
	if isPatch {
		q := req.URL.Query()
		q.Add("patch", "true")
		req.URL.RawQuery = q.Encode()
	}

	resp, err := client.Http.Do(req)
	if err != nil {
		return nil, err
	}
	rbody, err := io.ReadAll(resp.Body)
	defer closeBody(cnx, resp.Body)
	if err != nil {
		return nil, err
	}

	var dresp PublishResponse
	err = kjson.Unmarshal(rbody, &dresp)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusCreated {
		return nil, errors.New(dresp.Message)
	}

	if !dresp.Success {
		return nil, &PublishError{Messages: dresp.Errors}
	}

	return &dresp, nil
}

type Deployment struct {
	Version     string           `json:"version"`
	Env         DataStructureEnv `json:"env"`
	ContentHash string           `json:"contentHash"`
}

type ListResponse struct {
	Hash        string                  `json:"hash"`
	Vendor      string                  `json:"vendor"`
	Format      string                  `json:"format"`
	Name        string                  `json:"name"`
	Meta        model.DataStructureMeta `json:"meta"`
	Deployments []Deployment            `json:"deployments"`
}

func GetIgluCentralListing(cnx context.Context, client *ApiClient) ([]string, error) {
	req, err := http.NewRequestWithContext(cnx, http.MethodGet, "https://com-iglucentral-eu1-prod.iglu.snplow.net/api/schemas", nil)
	if err != nil {
		return nil, err
	}

	resp, err := client.Http.Do(req)
	if err != nil {
		return nil, err
	}
	rbody, err := io.ReadAll(resp.Body)
	defer closeBody(cnx, resp.Body)
	if err != nil {
		return nil, err
	}

	var list []string
	err = kjson.Unmarshal(rbody, &list)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("not expected response code %d", resp.StatusCode)
	}

	return list, err
}

func GetDataStructureListing(cnx context.Context, client *ApiClient) ([]ListResponse, error) {
	req, err := http.NewRequestWithContext(cnx, http.MethodGet, client.BaseUrl+"/data-structures/v1", nil)
	if err != nil {
		return nil, err
	}

	addStandardHeaders(req, client)
	resp, err := client.Http.Do(req)
	if err != nil {
		return nil, err
	}
	rbody, err := io.ReadAll(resp.Body)
	defer closeBody(cnx, resp.Body)
	if err != nil {
		return nil, err
	}

	var listResp []ListResponse
	err = kjson.Unmarshal(rbody, &listResp)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("not expected response code %d", resp.StatusCode)
	}
	return listResp, nil
}

func GetDataStructureDeployments(cnx context.Context, client *ApiClient, dsHash string) ([]Deployment, error) {
	req, err := http.NewRequestWithContext(cnx, http.MethodGet, fmt.Sprintf("%s/data-structures/v1/%s/deployments?from=0&size=1000000000", client.BaseUrl, dsHash), nil)
	if err != nil {
		return nil, err
	}

	addStandardHeaders(req, client)
	resp, err := client.Http.Do(req)
	if err != nil {
		return nil, err
	}
	defer closeBody(cnx, resp.Body)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("not expected response code %d", resp.StatusCode)
	}

	rbody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var deploys []Deployment
	err = kjson.Unmarshal(rbody, &deploys)
	if err != nil {
		return nil, err
	}

	return deploys, nil
}

func GetAllDataStructures(cnx context.Context, client *ApiClient, match []string, includeLegacy bool) ([]model.DataStructure, error) {
	listResp, err := GetDataStructureListing(cnx, client)
	if err != nil {
		return nil, err
	}

	dsDataMap, err := getLatestSchemaVersions(cnx, client)
	if err != nil {
		return nil, err
	}

	var res []model.DataStructure
	var skippedCount int
	var includedLegacyCount int

	for _, dsResp := range listResp {
		if !matchesAnyPrefix(dsResp, match) {
			continue
		}

		devVersions := devDeploymentVersions(dsResp.Deployments)
		meta := dsResp.Meta
		if meta.SchemaType == "" {
			if !includeLegacy {
				skippedCount += len(devVersions)
				continue
			}
			includedLegacyCount += len(devVersions)
			meta.SchemaType = "entity"
		}

		for _, version := range devVersions {
			dataStructure := model.DataStructure{ApiVersion: "v1", ResourceType: "data-structure", Meta: meta, Data: dsDataMap[fmt.Sprintf("%s-%s-%s-%s", dsResp.Vendor, dsResp.Name, dsResp.Format, version)]}
			res = append(res, dataStructure)
		}
	}

	if skippedCount > 0 {
		slog.Info("skipped legacy data structures with empty schemaType", "count", skippedCount, "note", "use --include-legacy to include them")
	}
	if includedLegacyCount > 0 {
		slog.Warn("included legacy data structures with empty schemaType, converted to 'entity'", "count", includedLegacyCount)
	}

	return res, nil
}

func getLatestSchemaVersions(cnx context.Context, client *ApiClient) (map[string]map[string]any, error) {
	var dsData []map[string]any

	req, err := http.NewRequestWithContext(cnx, http.MethodGet, client.BaseUrl+"/data-structures/v1/schemas/versions?latest=true", nil)
	if err != nil {
		return nil, err
	}

	addStandardHeaders(req, client)
	resp, err := client.Http.Do(req)
	if err != nil {
		return nil, err
	}
	rbody, err := io.ReadAll(resp.Body)
	defer closeBody(cnx, resp.Body)
	if err != nil {
		return nil, err
	}

	err = kjson.Unmarshal(rbody, &dsData)
	if err != nil {
		return nil, err
	}

	dsDataMap := map[string]map[string]any{}
	for _, ds := range dsData {
		self, ok := ds["self"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("wrong data structure self section %s", ds["self"])
		}
		dsDataMap[fmt.Sprintf("%s-%s-%s-%s", self["vendor"], self["name"], self["format"], self["version"])] = ds
	}

	return dsDataMap, nil
}

func GetAllSchemaVersions(cnx context.Context, client *ApiClient) ([]map[string]any, error) {
	req, err := http.NewRequestWithContext(cnx, http.MethodGet, client.BaseUrl+"/data-structures/v1/schemas/versions", nil)
	if err != nil {
		return nil, err
	}

	addStandardHeaders(req, client)
	resp, err := client.Http.Do(req)
	if err != nil {
		return nil, err
	}
	defer closeBody(cnx, resp.Body)
	rbody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("not expected response code %d", resp.StatusCode)
	}

	var schemas []map[string]any
	err = kjson.Unmarshal(rbody, &schemas)
	if err != nil {
		return nil, err
	}

	return schemas, nil
}

func matchesAnyPrefix(dsResp ListResponse, match []string) bool {
	matched := false
	for _, m := range match {
		dsUri := fmt.Sprintf("%s/%s/%s", dsResp.Vendor, dsResp.Name, dsResp.Format)
		if strings.HasPrefix(dsUri, m) {
			matched = true
		}

		slog.Debug("fetching data structure", "match", m, "dsUri", dsUri, "result", matched)
	}

	return matched || len(match) == 0
}

func devDeploymentVersions(deployments []Deployment) []string {
	var versions []string
	for _, deployment := range deployments {
		if deployment.Env == DEV {
			versions = append(versions, deployment.Version)
		}
	}
	return versions
}

func GetAllDataStructuresDrafts(cnx context.Context, client *ApiClient, match []string) ([]model.DataStructure, error) {
	var res []model.DataStructure
	var dsData []map[string]any

	req, err := http.NewRequestWithContext(cnx, http.MethodGet, client.BaseUrl+"/data-structure-drafts/v1/schemas", nil)
	if err != nil {
		return nil, err
	}

	addStandardHeaders(req, client)
	resp, err := client.Http.Do(req)
	if err != nil {
		return nil, err
	}
	rbody, err := io.ReadAll(resp.Body)
	defer closeBody(cnx, resp.Body)
	if err != nil {
		return nil, err
	}

	err = kjson.Unmarshal(rbody, &dsData)
	if err != nil {
		return nil, err
	}

	for _, ds := range dsData {
		if !draftMatchesAnyPrefix(ds, match) {
			continue
		}
		res = append(res, model.DataStructure{
			ApiVersion:   "v1",
			ResourceType: "data-structure",
			Meta: model.DataStructureMeta{
				Hidden:     false,
				SchemaType: "entity",
				CustomData: map[string]string{},
			},
			Data: ds,
		})
	}

	return res, nil
}

func draftMatchesAnyPrefix(ds map[string]any, match []string) bool {
	if len(match) == 0 {
		return true
	}
	self, ok := ds["self"].(map[string]any)
	if !ok {
		return false
	}
	dsUri := fmt.Sprintf("%s/%s/%s", self["vendor"], self["name"], self["format"])
	for _, m := range match {
		if strings.HasPrefix(dsUri, m) {
			return true
		}
	}
	return false
}

func MetadateUpdate(cnx context.Context, client *ApiClient, ds *model.DataStructure, managedFrom string) error {
	data, err := ds.ParseData()
	if err != nil {
		return err
	}

	body := fullMeta{
		Hidden:      &ds.Meta.Hidden,
		SchemaType:  ds.Meta.SchemaType,
		CustomData:  &ds.Meta.CustomData,
		LockStatus:  "locked",
		ManagedFrom: managedFrom,
	}

	return patchMeta(cnx, client, &data.Self, body)
}

func metadataLock(cnx context.Context, client *ApiClient, ds *model.DataStructure, managedFrom string) error {
	data, err := ds.ParseData()
	if err != nil {
		return err
	}

	body := fullMeta{LockStatus: "locked", ManagedFrom: managedFrom}

	return patchMeta(cnx, client, &data.Self, body)
}

func patchMeta(cnx context.Context, client *ApiClient, ds *model.DataStructureSelf, fullMeta fullMeta) error {
	toHash := fmt.Sprintf("%s-%s-%s-%s", client.OrgId, ds.Vendor, ds.Name, ds.Format)
	dsHash := sha256.Sum256([]byte(toHash))

	body, err := json.Marshal(fullMeta)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("%s/data-structures/v1/%x/meta", client.BaseUrl, dsHash)
	req, err := http.NewRequestWithContext(cnx, http.MethodPatch, url, bytes.NewBuffer(body))
	if err != nil {
		return err
	}

	addStandardHeaders(req, client)

	resp, err := client.Http.Do(req)
	if err != nil {
		return err
	}
	defer closeBody(cnx, resp.Body)

	if resp.StatusCode != http.StatusOK {
		rbody, err := io.ReadAll(resp.Body)
		if err != nil {
			return err
		}

		var dresp msgResponse
		err = kjson.Unmarshal(rbody, &dresp)
		if err != nil {
			return errors.Join(err, errors.New("bad response with no message"))
		}

		return fmt.Errorf("bad response: %s", dresp.Message)
	}

	return nil
}
