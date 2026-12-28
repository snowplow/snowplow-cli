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
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
)

type receivedEvent struct {
	ID       string            `json:"event_id"`
	AppID    string            `json:"app_id"`
	Vendor   string            `json:"event_vendor"`
	Name     string            `json:"event_name"`
	Format   string            `json:"event_format"`
	Version  string            `json:"event_version"`
	Specs    []matchedSpec     `json:"contexts_com_snowplowanalytics_snowplow_event_specification_1"`
	Checks   []specCheck       `json:"contexts_com_snowplowanalytics_snowplow_event_specification_validation_1"`
	Failures []json.RawMessage `json:"contexts_com_snowplowanalytics_snowplow_failure_1"`
}

type matchedSpec struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s matchedSpec) label() string {
	if s.Name != "" {
		return s.Name
	}
	return s.ID
}

type specCheck struct {
	IsValid bool `json:"isValid"`
	Errors  []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

func (c specCheck) messages() []string {
	var messages []string
	for _, e := range c.Errors {
		messages = append(messages, e.Message)
	}
	return messages
}

type list []string

func (l list) String() string {
	return strings.Join(l, ", ")
}

type eventReport struct {
	level   slog.Level
	message string
	attrs   []any
}

func describeEvent(line string) (eventReport, bool) {
	var event receivedEvent
	err := json.Unmarshal([]byte(line), &event)
	if err != nil || event.ID == "" || len(event.Failures) > 0 {
		return eventReport{}, false
	}

	attrs := []any{
		"schema", fmt.Sprintf("iglu:%s/%s/%s/%s", event.Vendor, event.Name, event.Format, event.Version),
		"app_id", event.AppID,
	}
	var specs list
	for _, spec := range event.Specs {
		specs = append(specs, spec.label())
	}
	if len(specs) > 0 {
		attrs = append(attrs, "event_specifications", specs)
	}

	var mismatches list
	for _, check := range event.Checks {
		if !check.IsValid {
			mismatches = append(mismatches, check.messages()...)
		}
	}
	if len(mismatches) > 0 {
		attrs = append(attrs, "errors", mismatches)
		return eventReport{level: slog.LevelWarn, message: "event does not match its event specification", attrs: attrs}, true
	}

	return eventReport{level: slog.LevelInfo, message: "event received", attrs: attrs}, true
}
