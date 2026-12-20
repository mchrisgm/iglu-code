package api

import (
	"bytes"
	"context"
	"encoding/csv"
	"html/template"
	"net/http"
	"strconv"
	"time"

	"github.com/mchrisgm/iglu-code/internal/accessreviews"
	"github.com/mchrisgm/iglu-code/internal/audit"
)

// GetAccessReviewReport writes a campaign's report as CSV or a page to print
// (spec §13.3).
func (s *Server) GetAccessReviewReport(ctx context.Context, request GetAccessReviewReportRequestObject) (GetAccessReviewReportResponseObject, error) {
	format := request.Params.Format
	if !format.Valid() {
		return refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Choose csv or html."}}, nil
	}
	c, err := s.reviews.Get(ctx, request.Id.String())
	if r, ok := reviewRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	items, err := s.reviews.Items(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	sum := accessreviews.Summarize(c, items, now)
	var buf bytes.Buffer
	if format == GetAccessReviewReportParamsFormatCsv {
		err = reviewCSV(&buf, items, sum)
	} else {
		err = reviewPage.Execute(&buf, reviewReport{Campaign: c, Items: items, Summary: sum, At: now})
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "access_review.report", TargetType: "access_review", TargetID: c.ID, Outcome: audit.Success,
		Details: map[string]any{"format": string(format)}})
	name := `attachment; filename="access-review-` + c.ID + `.` + string(format) + `"`
	headers := GetAccessReviewReport200ResponseHeaders{ContentDisposition: &name}
	if format == GetAccessReviewReportParamsFormatCsv {
		return GetAccessReviewReport200TextcsvResponse{Body: &buf, Headers: headers, ContentLength: int64(buf.Len())}, nil
	}
	return GetAccessReviewReport200TexthtmlResponse{Body: &buf, Headers: headers, ContentLength: int64(buf.Len())}, nil
}

func (r refused) VisitGetAccessReviewReportResponse(w http.ResponseWriter) error { return r.write(w) }

var reviewCSVHeader = []string{"subject_type", "group", "person", "reviewer", "decision", "answered_by", "decided_at",
	"reason", "applied_at", "apply_error", "overdue"}

// reviewCSV writes one row per item; overdue marks what nobody answered by
// the due date.
func reviewCSV(w *bytes.Buffer, items []accessreviews.Item, sum accessreviews.Summary) error {
	c := csv.NewWriter(w)
	if err := c.Write(reviewCSVHeader); err != nil {
		return err
	}
	pastDue := len(sum.Overdue) > 0
	for _, i := range items {
		reviewer := i.ReviewerName
		if i.ReviewerID == "" {
			reviewer = accessreviews.PoolName(i.ReviewerPool)
		}
		overdue := pastDue && i.DecidedBy == "" && i.SubjectType != "external_member"
		row := []string{i.SubjectType, i.GroupName, i.UserName, reviewer, i.Decision, i.DeciderName, stamp(i.DecidedAt),
			i.Reason, stamp(i.AppliedAt), i.ApplyError, strconv.FormatBool(overdue)}
		for n, cell := range row {
			row[n] = csvSafe(cell)
		}
		if err := c.Write(row); err != nil {
			return err
		}
	}
	c.Flush()
	return c.Error()
}

func stamp(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

type reviewReport struct {
	Campaign accessreviews.Campaign
	Items    []accessreviews.Item
	Summary  accessreviews.Summary
	At       time.Time
}

func (r reviewReport) Removals() []accessreviews.Item {
	var out []accessreviews.Item
	for _, i := range r.Items {
		if i.Decision == "remove" {
			out = append(out, i)
		}
	}
	return out
}

// reviewPage is plain and self-contained so it prints, or saves as PDF, from
// any browser. html/template escapes every name and reason.
var reviewPage = template.Must(template.New("report").Funcs(template.FuncMap{
	"day":  func(t time.Time) string { return t.UTC().Format("2 Jan 2006") },
	"when": func(t *time.Time) string { return stampDay(t) },
	"pool": accessreviews.PoolName,
}).Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>Access review report: {{.Campaign.Name}}</title>
<style>
@page { size: A4; margin: 16mm; }
body { font: 10.5pt/1.45 system-ui, sans-serif; color: #0b1b2e; margin: 0 auto; max-width: 60rem; padding: 1.5rem; }
h1 { font-size: 16pt; margin: 0 0 .25rem; }
h2 { font-size: 12pt; margin: 1.5rem 0 .5rem; }
p.meta { color: #3d4f63; margin: 0; }
dl { display: grid; grid-template-columns: repeat(4, auto); gap: .25rem 1.25rem; justify-content: start; }
dt { color: #3d4f63; } dd { margin: 0; font-weight: 600; }
table { border-collapse: collapse; width: 100%; }
th, td { text-align: left; padding: .3rem .5rem; border-bottom: 1px solid #c9d3de; vertical-align: top; }
th { font-weight: 600; }
tr { break-inside: avoid; }
</style>
</head>
<body>
<h1>Access review report: {{.Campaign.Name}}</h1>
<p class="meta">Status {{.Campaign.Status}}. Due {{day .Campaign.DueAt}}. Unanswered items: {{.Campaign.AutoAction}}. Report made {{day .At}}.</p>

<h2>Summary</h2>
<dl>
<dt>Completion</dt><dd>{{.Summary.CompletionPercent}}% ({{.Summary.Answered}} of {{.Summary.ToDecide}})</dd>
<dt>Kept</dt><dd>{{.Summary.Kept}}</dd>
<dt>Removed</dt><dd>{{.Summary.Removed}}</dd>
<dt>By the review's rule</dt><dd>{{.Summary.AutoDecided}}</dd>
<dt>Removals done</dt><dd>{{.Summary.Applied}}</dd>
<dt>Removals refused</dt><dd>{{.Summary.Failed}}</dd>
</dl>

<h2>Overdue reviewers</h2>
{{if .Summary.Overdue}}<table>
<thead><tr><th scope="col">Reviewer</th><th scope="col">Unanswered items</th></tr></thead>
<tbody>{{range .Summary.Overdue}}<tr><td>{{.Name}}</td><td>{{.Items}}</td></tr>{{end}}</tbody>
</table>{{else}}<p>Nobody, so far.</p>{{end}}

<h2>Removals</h2>
{{with .Removals}}<table>
<thead><tr><th scope="col">Person</th><th scope="col">Access</th><th scope="col">Reason</th><th scope="col">Decided by</th><th scope="col">Done</th></tr></thead>
<tbody>{{range .}}<tr><td>{{.UserName}}</td><td>{{.SubjectType}}{{with .GroupName}} in {{.}}{{end}}</td><td>{{.Reason}}</td><td>{{or .DeciderName "The review's rule"}}</td><td>{{if .ApplyError}}Refused: {{.ApplyError}}{{else}}{{when .AppliedAt}}{{end}}</td></tr>{{end}}</tbody>
</table>{{else}}<p>None.</p>{{end}}

<h2>Every item</h2>
<table>
<thead><tr><th scope="col">Person</th><th scope="col">Access</th><th scope="col">Reviewer</th><th scope="col">Decision</th><th scope="col">Answered by</th><th scope="col">On</th></tr></thead>
<tbody>{{range .Items}}<tr><td>{{.UserName}}</td><td>{{.SubjectType}}{{with .GroupName}} in {{.}}{{end}}</td><td>{{or .ReviewerName (pool .ReviewerPool)}}</td><td>{{or .Decision "Not decided"}}</td><td>{{.DeciderName}}</td><td>{{when .DecidedAt}}</td></tr>{{end}}</tbody>
</table>
</body>
</html>
`))

func stampDay(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format("2 Jan 2006")
}
