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
)

type receivedEvent struct {
	ID       string            `json:"event_id"`
	AppID    string            `json:"app_id"`
	Vendor   string            `json:"event_vendor"`
	Name     string            `json:"event_name"`
	Format   string            `json:"event_format"`
	Version  string            `json:"event_version"`
	Failures []json.RawMessage `json:"contexts_com_snowplowanalytics_snowplow_failure_1"`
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
	return eventReport{level: slog.LevelInfo, message: "event received", attrs: attrs}, true
}
