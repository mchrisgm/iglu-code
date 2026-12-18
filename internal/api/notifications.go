package api

import (
	"context"
	"errors"
	"slices"

	"github.com/mchrisgm/iglu-code/internal/notify"
)

// ListNotifications answers with the signed-in person's notices, newest
// first, and how many are unread (spec §22).
func (s *Server) ListNotifications(ctx context.Context, request ListNotificationsRequestObject) (ListNotificationsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListNotifications401JSONResponse{ErrorJSONResponse{Error: unauthenticated.Error, Message: unauthenticated.Message}}, nil
	}
	limit := 20
	if request.Params.Limit != nil {
		limit = min(max(*request.Params.Limit, 1), 100)
	}
	before := ""
	if request.Params.Before != nil {
		before = request.Params.Before.String()
	}
	got, err := s.notify.List(ctx, session.UserID, before, limit)
	if err != nil {
		return nil, err
	}
	unread, err := s.notify.Unread(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	out := ListNotifications200JSONResponse{Notifications: make([]Notification, 0, len(got)), Unread: unread}
	for _, n := range got {
		out.Notifications = append(out.Notifications, Notification{
			Id: uuidOf(n.ID), Kind: n.Kind, Title: n.Title, Body: n.Body, Link: n.Link,
			Severity: NotificationSeverity(n.Severity), CreatedAt: n.CreatedAt, ReadAt: n.ReadAt,
		})
	}
	if len(got) == limit {
		last := out.Notifications[len(out.Notifications)-1].Id
		out.NextBefore = &last
	}
	return out, nil
}

// MarkNotificationsRead marks the listed notices read, or all of them.
func (s *Server) MarkNotificationsRead(ctx context.Context, request MarkNotificationsReadRequestObject) (MarkNotificationsReadResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return MarkNotificationsRead401JSONResponse{ErrorJSONResponse{Error: unauthenticated.Error, Message: unauthenticated.Message}}, nil
	}
	var ids []string
	if request.Body != nil && request.Body.Ids != nil {
		for _, id := range *request.Body.Ids {
			ids = append(ids, id.String())
		}
	}
	if _, err := s.notify.MarkRead(ctx, session.UserID, ids); err != nil {
		return nil, err
	}
	unread, err := s.notify.Unread(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	return MarkNotificationsRead200JSONResponse{Unread: unread}, nil
}

// ListNotificationKinds lists every kind of notice and whether the signed-in
// person has muted it.
func (s *Server) ListNotificationKinds(ctx context.Context, _ ListNotificationKindsRequestObject) (ListNotificationKindsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListNotificationKinds401JSONResponse{ErrorJSONResponse{Error: unauthenticated.Error, Message: unauthenticated.Message}}, nil
	}
	muted, err := s.notify.Mutes(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	out := ListNotificationKinds200JSONResponse{Kinds: make([]NotificationKind, len(notify.Kinds))}
	for i, k := range notify.Kinds {
		out.Kinds[i] = NotificationKind{Id: k.ID, Label: k.Label, Critical: k.Critical, Muted: slices.Contains(muted, k.ID)}
	}
	return out, nil
}

// SetNotificationMute mutes or unmutes one kind for the signed-in person.
func (s *Server) SetNotificationMute(ctx context.Context, request SetNotificationMuteRequestObject) (SetNotificationMuteResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return SetNotificationMute401JSONResponse{ErrorJSONResponse{Error: unauthenticated.Error, Message: unauthenticated.Message}}, nil
	}
	if request.Body == nil {
		return SetNotificationMute422JSONResponse{Error: "invalid", Message: "Say whether the kind is muted."}, nil
	}
	if err := s.notify.SetMute(ctx, session.UserID, request.Kind, request.Body.Muted); err != nil {
		if errors.Is(err, notify.ErrInvalid) {
			return SetNotificationMute422JSONResponse{Error: "invalid", Message: "This kind of notice does not exist or cannot be muted."}, nil
		}
		return nil, err
	}
	return SetNotificationMute204Response{}, nil
}
