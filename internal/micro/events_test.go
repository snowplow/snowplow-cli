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
	base := []any{"schema", "iglu:com.acme/click/jsonschema/1-0-0", "app_id", "web"}
	with := func(extra ...any) []any { return append(append([]any{}, base...), extra...) }

	cases := map[string]struct {
		line string
		want eventReport
	}{
		"event without event specifications": {
			line: `{` + eventFields + `}`,
			want: eventReport{level: slog.LevelInfo, message: "event received", attrs: base},
		},
		"event matching event specifications": {
			line: `{` + eventFields + `,"contexts_com_snowplowanalytics_snowplow_event_specification_1":[{"id":"1","name":"Click buy","version":2},{"id":"2"}]}`,
			want: eventReport{level: slog.LevelInfo, message: "event received", attrs: with("event_specifications", list{"Click buy", "2"})},
		},
		"event that passes the check of its event specification": {
			line: `{` + eventFields + `,"contexts_com_snowplowanalytics_snowplow_event_specification_validation_1":[{"isValid":true}]}`,
			want: eventReport{level: slog.LevelInfo, message: "event received", attrs: base},
		},
		"event that fails the check of its event specification": {
			line: `{` + eventFields + `,"contexts_com_snowplowanalytics_snowplow_event_specification_1":[{"id":"1"}],` +
				`"contexts_com_snowplowanalytics_snowplow_event_specification_validation_1":[{"isValid":true,"errors":[{"message":"ignored"}]},{"isValid":false,"errors":[{"message":"$.label: wrong"},{"message":"too few entities"}]}]}`,
			want: eventReport{
				level:   slog.LevelWarn,
				message: "event does not match its event specification",
				attrs:   with("event_specifications", list{"1"}, "errors", list{"$.label: wrong", "too few entities"}),
			},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, ok := describeEvent(c.line)
			if !ok {
				t.Fatal("the event was not reported")
			}
			if diff := cmp.Diff(c.want, got, cmp.AllowUnexported(eventReport{})); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func TestList_PrintsCommaSeparated(t *testing.T) {
	if got := (list{"Click buy", "View"}).String(); got != "Click buy, View" {
		t.Fatalf("got %q", got)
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
