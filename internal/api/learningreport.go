package api

import (
	"bytes"
	"context"
	"encoding/csv"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/learning"
)

// GetLearningReport is Admin → Learning → Completion (spec §29.3): by group
// and tutorial, for the people learning.report reaches and the groups the
// caller owns.
func (s *Server) GetLearningReport(ctx context.Context, request GetLearningReportRequestObject) (GetLearningReportResponseObject, error) {
	session, held, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	everywhere, centres, scopes := held.Reach("learning.report")
	groupIDs, err := s.roles.GroupsIn(ctx, scopes)
	if err != nil {
		return nil, err
	}
	if session.AuthProvider == identity.Microsoft && s.groups != nil {
		owned, _, err := s.groups.OwnedBy(ctx, session.UserID)
		if err != nil {
			return nil, err
		}
		for id := range owned {
			groupIDs = append(groupIDs, id)
		}
	}
	reach := learning.Reach{Everywhere: everywhere, CostCentres: centres}
	for _, id := range groupIDs {
		var u pgtype.UUID
		if err := u.Scan(id); err != nil {
			return nil, err
		}
		reach.Groups = append(reach.Groups, u)
	}
	report, err := s.learning.Report(ctx, s.entitlements, reach, time.Now())
	if err != nil {
		return nil, err
	}
	cat, err := s.learning.Catalogue(ctx)
	if err != nil {
		return nil, err
	}
	rows := make([]LearningReportRow, len(report))
	for i, r := range report {
		rows[i] = LearningReportRow{GroupId: r.GroupID.Bytes, GroupName: r.GroupName, Members: r.Members, TutorialId: r.TutorialID,
			TutorialTitle: cat[r.TutorialID].Title, Completed: r.Completed, InProgress: r.InProgress, Overdue: r.Overdue}
		if r.Scored > 0 {
			avg := (r.Scores + r.Scored/2) / r.Scored
			rows[i].AverageScore = &avg
		}
	}
	format := "json"
	if f := request.Params.Format; f != nil {
		format = string(*f)
	}
	s.record(ctx, audit.Event{Action: "learning.report", TargetType: "tutorial", Outcome: audit.Success,
		Details: map[string]any{"format": format, "rows": len(rows)}})
	if format != "csv" {
		return GetLearningReport200JSONResponse{Body: struct {
			Rows []LearningReportRow `json:"rows"`
		}{rows}}, nil
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"group", "members", "tutorial", "title", "completed", "in_progress", "overdue", "average_score"})
	for _, r := range rows {
		avg := ""
		if r.AverageScore != nil {
			avg = strconv.Itoa(*r.AverageScore)
		}
		_ = w.Write([]string{csvSafe(r.GroupName), strconv.Itoa(r.Members), r.TutorialId, csvSafe(r.TutorialTitle),
			strconv.Itoa(r.Completed), strconv.Itoa(r.InProgress), strconv.Itoa(r.Overdue), avg})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	name := `attachment; filename="learning-completion-` + time.Now().UTC().Format("2006-01-02") + `.csv"`
	return GetLearningReport200TextcsvResponse{Body: &buf, ContentLength: int64(buf.Len()),
		Headers: GetLearningReport200ResponseHeaders{ContentDisposition: &name}}, nil
}
