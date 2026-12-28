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
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
)

const (
	specSchemaPrefix       = "iglu:com.snowplowanalytics.snowplow/event_specification/"
	validationSchemaPrefix = "iglu:com.snowplowanalytics.snowplow/event_specification_validation/"
	failureSchemaPrefix    = "iglu:com.snowplowanalytics.snowplow/failure/"
)

var microAPI = &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 30 * time.Second}

type DumpOptions struct {
	Port   int
	Output string
	Schema string
	AppID  string
	Full   bool
	Reset  bool
}

type eventStatus string

const (
	statusValid        eventStatus = "valid"
	statusSpecMismatch eventStatus = "spec_mismatch"
	statusFailed       eventStatus = "failed"
)

type selfDescribing struct {
	Schema string          `json:"schema"`
	Data   json.RawMessage `json:"data"`
}

type eventRecord struct {
	Status   eventStatus                `json:"status"`
	Time     time.Time                  `json:"time,omitzero"`
	ID       string                     `json:"event_id,omitempty"`
	AppID    string                     `json:"app_id,omitempty"`
	Schema   string                     `json:"schema,omitempty"`
	Data     json.RawMessage            `json:"data,omitempty"`
	Entities []selfDescribing           `json:"entities,omitempty"`
	Specs    []string                   `json:"event_specifications,omitempty"`
	Errors   []string                   `json:"errors,omitempty"`
	Fields   map[string]json.RawMessage `json:"fields,omitempty"`
	Request  json.RawMessage            `json:"request,omitempty"`
}

type goodRow struct {
	Event enrichedEvent `json:"event"`
}

type badRow struct {
	Payload struct {
		Context struct {
			Timestamp time.Time `json:"timestamp"`
		} `json:"context"`
	} `json:"collectorPayload"`
	Errors []string `json:"errors"`
}

type failureReport struct {
	Data struct {
		Failure json.RawMessage `json:"failure"`
		Payload json.RawMessage `json:"payload"`
	} `json:"data"`
}

type failureEntity struct {
	Schema string          `json:"schema"`
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Message string `json:"message"`
		Source  string `json:"source"`
		Path    string `json:"path"`
	} `json:"errors"`
}

type enrichedEvent map[string]json.RawMessage

func (e enrichedEvent) text(field string) string {
	var value string
	_ = json.Unmarshal(e[field], &value)
	return value
}

func (e enrichedEvent) nested(field string, target any) error {
	raw := e[field]
	if len(raw) == 0 {
		return nil
	}
	if raw[0] == '"' {
		raw = []byte(e.text(field))
	}
	err := json.Unmarshal(raw, target)
	if err != nil {
		return fmt.Errorf("field %s of event %s: %w", field, e.text("event_id"), err)
	}
	return nil
}

func (e enrichedEvent) schema() string {
	if e.text("event_vendor") == "" {
		return ""
	}
	return schemaKey{vendor: e.text("event_vendor"), name: e.text("event_name"), format: e.text("event_format"), version: e.text("event_version")}.uri()
}

func (e enrichedEvent) data() (json.RawMessage, error) {
	fields := map[string][]string{
		"page_view":        {"page_url", "page_title", "page_referrer"},
		"page_ping":        {"page_url", "pp_xoffset_min", "pp_xoffset_max", "pp_yoffset_min", "pp_yoffset_max"},
		"struct":           {"se_category", "se_action", "se_label", "se_property", "se_value"},
		"transaction":      {"tr_orderid", "tr_affiliation", "tr_total", "tr_tax", "tr_shipping", "tr_city", "tr_state", "tr_country", "tr_currency"},
		"transaction_item": {"ti_orderid", "ti_sku", "ti_name", "ti_category", "ti_price", "ti_quantity", "ti_currency"},
	}[e.text("event")]
	if fields == nil {
		var event struct {
			Data selfDescribing `json:"data"`
		}
		err := e.nested("unstruct_event", &event)
		return event.Data.Data, err
	}

	data := map[string]json.RawMessage{}
	for _, field := range fields {
		if !isNull(e[field]) {
			data[field] = e[field]
		}
	}
	if len(data) == 0 {
		return nil, nil
	}
	return json.Marshal(data)
}

func (e enrichedEvent) otherFields() map[string]json.RawMessage {
	fields := map[string]json.RawMessage{}
	for name, value := range e {
		if !isNull(value) && !slices.Contains([]string{"unstruct_event", "contexts", "derived_contexts"}, name) {
			fields[name] = value
		}
	}
	return fields
}

func isNull(value json.RawMessage) bool {
	return len(value) == 0 || string(value) == "null"
}

func (e enrichedEvent) record(received time.Time, full bool) (eventRecord, error) {
	record := eventRecord{
		Status: statusValid,
		Time:   received,
		ID:     e.text("event_id"),
		AppID:  e.text("app_id"),
		Schema: e.schema(),
	}
	if full {
		record.Fields = e.otherFields()
	}

	data, err := e.data()
	if err != nil {
		return record, err
	}
	record.Data = data

	for _, field := range []string{"contexts", "derived_contexts"} {
		var entities struct {
			Data []selfDescribing `json:"data"`
		}
		err := e.nested(field, &entities)
		if err != nil {
			return record, err
		}
		for _, entity := range entities.Data {
			err := record.addEntity(entity)
			if err != nil {
				return record, err
			}
		}
	}
	return record, nil
}

func (r *eventRecord) addEntity(entity selfDescribing) error {
	switch {
	case strings.HasPrefix(entity.Schema, specSchemaPrefix):
		var spec matchedSpec
		err := json.Unmarshal(entity.Data, &spec)
		if err != nil {
			return err
		}
		r.Specs = append(r.Specs, spec.label())
	case strings.HasPrefix(entity.Schema, validationSchemaPrefix):
		var check specCheck
		err := json.Unmarshal(entity.Data, &check)
		if err != nil {
			return err
		}
		if !check.IsValid {
			r.Status = statusSpecMismatch
			r.Errors = append(r.Errors, check.messages()...)
		}
	case strings.HasPrefix(entity.Schema, failureSchemaPrefix):
		var failure failureEntity
		err := json.Unmarshal(entity.Data, &failure)
		if err != nil {
			return err
		}
		r.addFailure(failure)
	default:
		r.Entities = append(r.Entities, entity)
	}
	return nil
}

func (r *eventRecord) addFailure(failure failureEntity) {
	rejected := ""
	for _, e := range failure.Errors {
		rejected = e.Source
		message := strings.Join(strings.Fields(e.Message), " ")
		if e.Path != "" && !strings.HasPrefix(message, "$") {
			message = e.Path + ": " + message
		}
		if failure.Schema != "" && !strings.Contains(message, failure.Schema) {
			message = failure.Schema + ": " + message
		}
		r.Errors = append(r.Errors, message)
	}

	switch rejected {
	case "unstruct":
		r.Schema = failure.Schema
		r.Data = failure.Data
	case "contexts":
		r.Entities = append(r.Entities, selfDescribing{Schema: failure.Schema, Data: failure.Data})
	}
}

func (b badRow) record(full bool) (eventRecord, error) {
	record := eventRecord{Time: b.Payload.Context.Timestamp}
	if len(b.Errors) < 2 {
		record.Errors = b.Errors
	} else {
		for _, encoded := range b.Errors[1:] {
			err := record.addReport(encoded, full)
			if err != nil {
				return record, err
			}
		}
	}
	record.Status = statusFailed
	return record, nil
}

func (r *eventRecord) addReport(encoded string, full bool) error {
	var report failureReport
	err := json.Unmarshal([]byte(encoded), &report)
	if err != nil {
		return err
	}

	var payload struct {
		Enriched enrichedEvent `json:"enriched"`
	}
	err = json.Unmarshal(report.Data.Payload, &payload)
	if err != nil || payload.Enriched == nil {
		r.Errors = append(r.Errors, requestErrors(report.Data.Failure)...)
		if full {
			r.Request = report.Data.Payload
		}
		return nil
	}

	event, err := payload.Enriched.record(r.Time, full)
	if len(event.Errors) == 0 {
		event.Errors = requestErrors(report.Data.Failure)
	}
	event.Errors = append(r.Errors, event.Errors...)
	*r = event
	return err
}

func requestErrors(failure json.RawMessage) []string {
	var report struct {
		Messages []json.RawMessage `json:"messages"`
	}
	err := json.Unmarshal(failure, &report)
	if err != nil || len(report.Messages) == 0 {
		return []string{string(failure)}
	}

	var messages []string
	for _, raw := range report.Messages {
		var invalid struct {
			Schema string `json:"schemaKey"`
			Error  struct {
				Reports []struct {
					Message string `json:"message"`
				} `json:"dataReports"`
			} `json:"error"`
		}
		err := json.Unmarshal(raw, &invalid)
		if err != nil || len(invalid.Error.Reports) == 0 {
			messages = append(messages, string(raw))
			continue
		}
		for _, r := range invalid.Error.Reports {
			messages = append(messages, invalid.Schema+": "+r.Message)
		}
	}
	return messages
}

func (o DumpOptions) wants(record eventRecord) bool {
	return strings.Contains(record.Schema, o.Schema) && (o.AppID == "" || record.AppID == o.AppID)
}

func (o DumpOptions) records(good []goodRow, bad []badRow) ([]eventRecord, error) {
	var records []eventRecord
	add := func(record eventRecord, err error) error {
		if err == nil && o.wants(record) {
			records = append(records, record)
		}
		return err
	}

	for _, row := range slices.Backward(good) {
		received, err := time.Parse(time.RFC3339, row.Event.text("collector_tstamp"))
		if err != nil {
			return nil, err
		}
		err = add(row.Event.record(received, o.Full))
		if err != nil {
			return nil, err
		}
	}
	for _, row := range slices.Backward(bad) {
		err := add(row.record(o.Full))
		if err != nil {
			return nil, err
		}
	}

	slices.SortStableFunc(records, func(a, b eventRecord) int { return a.Time.Compare(b.Time) })
	return records, nil
}

func (o DumpOptions) get(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/micro/%s", o.Port, path), nil)
	if err != nil {
		return nil, err
	}
	resp, err := microAPI.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach Micro on port %d, start it with 'snowplow-cli events sandbox start': %w", o.Port, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status %s from %s, is it Snowplow Micro?", resp.Status, req.URL)
	}
	return io.ReadAll(resp.Body)
}

func (o DumpOptions) read(ctx context.Context) ([]eventRecord, error) {
	var good []goodRow
	var bad []badRow
	for path, target := range map[string]any{"good": &good, "bad": &bad} {
		body, err := o.get(ctx, path)
		if err != nil {
			return nil, err
		}
		err = json.Unmarshal(body, target)
		if err != nil {
			return nil, fmt.Errorf("could not read the %s events of Micro: %w", path, err)
		}
	}
	return o.records(good, bad)
}

func encodeRecords(records []eventRecord) ([]byte, error) {
	buf := new(bytes.Buffer)
	encoder := json.NewEncoder(buf)
	encoder.SetEscapeHTML(false)
	for _, record := range records {
		err := encoder.Encode(record)
		if err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}

func Dump(ctx context.Context, opts DumpOptions, stdout io.Writer) error {
	err := checkPort(opts.Port)
	if err != nil {
		return err
	}
	records, err := opts.read(ctx)
	if err != nil {
		return err
	}
	lines, err := encodeRecords(records)
	if err != nil {
		return err
	}

	if opts.Output == "" {
		_, err = stdout.Write(lines)
	} else {
		err = os.WriteFile(opts.Output, lines, 0644)
	}
	if err != nil {
		return err
	}
	if opts.Output != "" {
		slog.Info("events written", "file", opts.Output, "count", len(records))
	}

	if opts.Reset {
		_, err = opts.get(ctx, "reset")
	}
	return err
}
