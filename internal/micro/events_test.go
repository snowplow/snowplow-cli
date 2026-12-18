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
	"log/slog"
	"testing"

	"github.com/google/go-cmp/cmp"
)

const eventFields = `"event_id":"e1","app_id":"web","event_vendor":"com.acme","event_name":"click","event_format":"jsonschema","event_version":"1-0-0"`

func TestDescribeEvent(t *testing.T) {
	got, ok := describeEvent(`{` + eventFields + `}`)
	if !ok {
		t.Fatal("the event was not reported")
	}

	want := eventReport{
		level:   slog.LevelInfo,
		message: "event received",
		attrs:   []any{"schema", "iglu:com.acme/click/jsonschema/1-0-0", "app_id", "web"},
	}
	if diff := cmp.Diff(want, got, cmp.AllowUnexported(eventReport{})); diff != "" {
		t.Fatal(diff)
	}
}

func TestDescribeEvent_SkipsWhatIsReportedElsewhere(t *testing.T) {
	cases := map[string]string{
		"event that failed validation": `{` + eventFields + `,"contexts_com_snowplowanalytics_snowplow_failure_1":[{"failureType":"ValidationError"}]}`,
		"line that is not json":        "Micro started",
		"json that is not an event":    `{"app_id":"web"}`,
	}
	for name, line := range cases {
		t.Run(name, func(t *testing.T) {
			got, ok := describeEvent(line)
			if ok {
				t.Fatalf("unexpected report: %+v", got)
			}
		})
	}
}
