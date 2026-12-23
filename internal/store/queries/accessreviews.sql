-- name: InsertReviewCampaign :one
INSERT INTO access_review_campaigns (name, scope_group_ids, reviewer_rule, reviewer_ids, cadence, start_at, due_at,
                                     auto_action_on_no_response, previous_id, created_by)
VALUES (@name, sqlc.narg(scope_group_ids)::uuid[], @reviewer_rule, @reviewer_ids::uuid[], @cadence, @start_at, @due_at,
        @auto_action_on_no_response, sqlc.narg(previous_id)::uuid, sqlc.narg(created_by)::uuid)
ON CONFLICT (previous_id) DO NOTHING
RETURNING id;

-- name: ReviewCampaigns :many
-- Newest first, with how far each has come.
SELECT sqlc.embed(c),
       count(i.id) FILTER (WHERE i.subject_type <> 'external_member')::int AS items,
       count(i.decision)::int AS decided,
       count(*) FILTER (WHERE i.decision = 'remove')::int AS removed
FROM access_review_campaigns c
LEFT JOIN access_review_items i ON i.campaign_id = c.id
WHERE (sqlc.narg(id)::uuid IS NULL OR c.id = sqlc.narg(id)::uuid)
GROUP BY c.id
ORDER BY c.start_at DESC, c.id;

-- name: LockReviewCampaign :one
SELECT * FROM access_review_campaigns WHERE id = $1 FOR UPDATE;

-- name: ReviewCampaignsToStart :many
SELECT id FROM access_review_campaigns WHERE status = 'scheduled' AND start_at <= @now ORDER BY start_at;

-- name: ReviewCampaignsToClose :many
-- Those due, and closed ones with removals still to make.
SELECT c.id FROM access_review_campaigns c
WHERE (c.status = 'open' AND c.due_at <= @now)
   OR (c.status = 'closed' AND EXISTS (SELECT 1 FROM access_review_items i
       WHERE i.campaign_id = c.id AND i.decision = 'remove' AND i.applied_at IS NULL))
ORDER BY c.due_at;

-- name: OpenReviewCampaigns :many
SELECT * FROM access_review_campaigns WHERE status = 'open' ORDER BY due_at;

-- name: SetReviewCampaignStatus :exec
UPDATE access_review_campaigns SET status = @status,
    started_at = CASE WHEN @status::text = 'open' THEN now() ELSE started_at END,
    closed_at = CASE WHEN @status::text = 'closed' THEN now() ELSE closed_at END
WHERE id = @id;

-- name: ReviewMemberships :many
-- Direct memberships that count now, in the groups a campaign reviews.
SELECT m.group_id, m.user_id FROM group_members m
JOIN groups g ON g.id = m.group_id
JOIN users u ON u.id = m.user_id
WHERE (sqlc.narg(groups)::uuid[] IS NULL OR m.group_id = ANY (sqlc.narg(groups)::uuid[]))
  AND (m.expires_at IS NULL OR m.expires_at > now()) AND u.merged_into IS NULL
ORDER BY g.name, m.user_id;

-- name: ReviewExternalMembers :many
-- People who are members through a linked Entra group or GitHub team.
SELECT DISTINCT l.group_id, i.user_id FROM group_external_links l
JOIN external_groups e ON e.provider = l.provider AND e.group_id = l.group_ref
JOIN identities i ON i.provider = e.provider AND i.subject = e.subject
WHERE (sqlc.narg(groups)::uuid[] IS NULL OR l.group_id = ANY (sqlc.narg(groups)::uuid[]))
ORDER BY l.group_id, i.user_id;

-- name: ReviewGroupOwners :many
SELECT group_id, user_id FROM group_owners ORDER BY group_id, user_id;

-- name: ReviewManagers :many
SELECT id, manager_user_id FROM users WHERE manager_user_id IS NOT NULL;

-- name: ReviewOverrides :many
SELECT user_id FROM user_overrides WHERE expires_at IS NULL OR expires_at > now() ORDER BY user_id;

-- name: ReviewGrants :many
SELECT id, user_id FROM grants WHERE expires_at > now() ORDER BY created_at;

-- name: ReviewRoleAssignments :many
-- A person or group named by text that no longer exists has nothing to review.
SELECT a.id, a.principal_type, a.principal_id FROM role_assignments a
WHERE (a.expires_at IS NULL OR a.expires_at > now())
  AND (a.principal_type <> 'user' OR EXISTS (SELECT 1 FROM users u WHERE u.id::text = a.principal_id))
  AND (a.principal_type <> 'iglu_group' OR EXISTS (SELECT 1 FROM groups g WHERE g.id::text = a.principal_id))
ORDER BY a.created_at;

-- name: InsertReviewItems :exec
-- One row per array position; an empty string in group_ids, user_ids or
-- reviewer_ids stands for none.
INSERT INTO access_review_items (campaign_id, subject_type, subject_id, group_id, user_id, reviewer_id, reviewer_pool)
SELECT @campaign_id::uuid, t.subject_type, t.subject_id, nullif(t.group_id, '')::uuid, nullif(t.user_id, '')::uuid,
       nullif(t.reviewer_id, '')::uuid, t.reviewer_pool
FROM (SELECT unnest(@subject_types::text[]) AS subject_type, unnest(@subject_ids::text[]) AS subject_id,
             unnest(@group_ids::text[]) AS group_id, unnest(@user_ids::text[]) AS user_id,
             unnest(@reviewer_ids::text[]) AS reviewer_id, unnest(@reviewer_pools::text[]) AS reviewer_pool) t
ON CONFLICT DO NOTHING;

-- name: ReviewItems :many
-- A campaign's items, or those a reviewer may decide in open campaigns (with the
-- members of their groups listed for information): their own, and those
-- left to a permission they hold, except their own access.
SELECT sqlc.embed(i), c.name AS campaign_name, c.due_at, c.status AS campaign_status,
       coalesce(g.name, '')::text AS group_name, coalesce(u.display_name, pu.email_normalised, '')::text AS user_name,
       coalesce(r.display_name, '')::text AS reviewer_name, coalesce(d.display_name, '')::text AS decider_name,
       u.last_login_at,
       (SELECT max(gi.last_active_at) FROM igloos gi WHERE gi.owner_id = i.user_id)::timestamptz AS last_igloo_activity_at,
       coalesce((SELECT jsonb_agg(jsonb_build_object('id', p.id, 'name', p.name, 'version', p.version) ORDER BY p.name)
                 FROM group_policies gp JOIN policies p ON p.id = gp.policy_id WHERE gp.group_id = i.group_id AND i.subject_type <> 'team_template'), '[]')::jsonb AS group_policies,
       coalesce((SELECT coalesce(cu.display_name, 'someone') || CASE WHEN bc.counterpart_json->>'type' = 'resource'
                     THEN ' (one ' || (bc.counterpart_json->>'kind') || ' only)' ELSE '' END || ', across ' || b.name
                 FROM barrier_crossings bc JOIN barriers b ON b.id = bc.barrier_id
                 LEFT JOIN users cu ON cu.id::text = coalesce(bc.counterpart_json->>'owner', bc.counterpart_json->>'id')
                 WHERE i.subject_type = 'barrier_crossing' AND bc.id::text = i.subject_id), '')::text AS crossing_detail,
       coalesce((SELECT ds.name || ' (' || replace(dg.mode, '_', '-') || ')'
                 FROM data_access_grants dg JOIN data_sources ds ON ds.id = dg.source_id
                 WHERE i.subject_type = 'data_grant' AND dg.id::text = i.subject_id), '')::text AS data_detail,
       coalesce((SELECT s.name FROM sites s WHERE i.subject_type = 'site' AND s.id::text = i.subject_id), '')::text AS site_detail,
       coalesce((SELECT t.name FROM templates t WHERE i.subject_type = 'team_template' AND t.id = i.subject_id ORDER BY t.built_at DESC LIMIT 1), '')::text AS template_detail
FROM access_review_items i
JOIN access_review_campaigns c ON c.id = i.campaign_id
LEFT JOIN groups g ON g.id = i.group_id
LEFT JOIN users u ON u.id = i.user_id
LEFT JOIN pending_users pu ON i.subject_type = 'pending_member' AND pu.id::text = split_part(i.subject_id, ':', 1)
LEFT JOIN users r ON r.id = i.reviewer_id
LEFT JOIN users d ON d.id = i.decided_by
WHERE (sqlc.narg(campaign)::uuid IS NULL OR i.campaign_id = sqlc.narg(campaign)::uuid)
  AND (sqlc.narg(item)::uuid IS NULL OR i.id = sqlc.narg(item)::uuid)
  AND (sqlc.narg(reviewer)::uuid IS NULL OR (c.status = 'open'
       AND i.user_id IS DISTINCT FROM sqlc.narg(reviewer)::uuid
       -- Nobody reviews a role they hold through its group.
       AND NOT (i.subject_type = 'role_assignment' AND i.group_id IS NOT NULL
                AND i.group_id IN (SELECT g FROM role_groups_of(sqlc.narg(reviewer)::uuid) AS g))
       -- Neither person in a crossing reviews it.
       AND NOT EXISTS (SELECT 1 FROM barrier_crossings bc WHERE i.subject_type = 'barrier_crossing' AND bc.id::text = i.subject_id
                       AND coalesce(bc.counterpart_json->>'owner', bc.counterpart_json->>'id') = sqlc.narg(reviewer)::uuid::text)
       AND (i.reviewer_id = sqlc.narg(reviewer)::uuid OR i.reviewer_id IS NULL AND i.reviewer_pool = ANY (@pools::text[])
            -- A linked group's members are shown to whoever reviews the group.
            OR i.subject_type = 'external_member' AND EXISTS (SELECT 1 FROM access_review_items m
                WHERE m.campaign_id = i.campaign_id AND m.group_id = i.group_id AND m.subject_type <> 'external_member'
                  AND m.user_id IS DISTINCT FROM sqlc.narg(reviewer)::uuid
                  AND (m.reviewer_id = sqlc.narg(reviewer)::uuid OR m.reviewer_id IS NULL AND m.reviewer_pool = ANY (@pools::text[]))))))
ORDER BY c.due_at, g.name NULLS LAST, u.display_name, i.subject_type, i.id;

-- name: LockReviewItem :one
SELECT * FROM access_review_items WHERE id = $1 FOR UPDATE;

-- name: DecideReviewItem :exec
UPDATE access_review_items SET decision = @decision, reason = @reason, decided_by = sqlc.narg(decided_by)::uuid, decided_at = now()
WHERE id = @id;

-- name: DelegateReviewItem :exec
UPDATE access_review_items SET reviewer_id = @reviewer_id, reviewer_pool = '' WHERE id = @id;

-- name: AutoDecideReviewItems :exec
-- What nobody answered by the due date follows the campaign's rule.
UPDATE access_review_items SET decision = @decision, reason = 'No response by the due date', decided_at = now()
WHERE campaign_id = @campaign_id AND decision IS NULL AND subject_type <> 'external_member';

-- name: ReviewRemovalsToApply :many
SELECT * FROM access_review_items WHERE campaign_id = @campaign_id AND decision = 'remove' AND applied_at IS NULL ORDER BY id;

-- name: MarkReviewItemApplied :exec
-- With again, the removal is not over: the next sweep makes it.
UPDATE access_review_items SET applied_at = CASE WHEN @again::bool THEN NULL ELSE now() END, apply_error = @apply_error WHERE id = @id;

-- name: ReviewCloseRecorded :one
SELECT EXISTS (SELECT 1 FROM audit_events WHERE action = 'access_review.close' AND target_id = @campaign_id::text);

-- name: ReviewDueReviewers :many
-- Who still has undecided items in a campaign: named reviewers, and the
-- permissions the rest are left to.
SELECT DISTINCT coalesce(reviewer_id::text, '')::text AS reviewer_id, reviewer_pool FROM access_review_items
WHERE campaign_id = @campaign_id AND decision IS NULL AND subject_type <> 'external_member';

-- name: RemoveReviewedMembership :execrows
DELETE FROM group_members WHERE group_id = @group_id AND user_id = @user_id;

-- name: RemoveReviewedOverride :execrows
DELETE FROM user_overrides WHERE user_id = @user_id;

-- name: EndReviewedGrant :execrows
UPDATE grants SET expires_at = greatest(now(), created_at + interval '1 millisecond') WHERE id = @id AND expires_at > now();

-- name: IsGroupOwner :one
SELECT EXISTS (SELECT 1 FROM group_owners WHERE group_id = @group_id AND user_id = @user_id);

-- name: ReviewCrossings :many
-- The wall crossings in force, for a campaign over everything (spec §13.3).
SELECT id, user_id FROM barrier_crossings WHERE status = 'approved' AND expires_at > now() ORDER BY created_at;

-- name: CrossingCounterpart :one
-- The other person in a crossing: a resource's owner for one to a resource.
SELECT coalesce(counterpart_json->>'owner', counterpart_json->>'id', '')::text FROM barrier_crossings WHERE id::text = @id::text;

-- name: RevokeReviewedCrossing :execrows
UPDATE barrier_crossings SET status = 'revoked', decided_at = now(), decision_note = 'Removed in an access review.'
WHERE id::text = @id::text AND status = 'approved';

-- name: ReviewPendingMembers :many
-- People invited into the groups a campaign reviews who never signed in.
SELECT m.group_id, m.pending_user_id FROM pending_memberships m
JOIN pending_users p ON p.id = m.pending_user_id
JOIN groups g ON g.id = m.group_id
WHERE p.status = 'pending' AND (sqlc.narg(groups)::uuid[] IS NULL OR m.group_id = ANY (sqlc.narg(groups)::uuid[]))
ORDER BY g.name, p.email_normalised;

-- name: ReviewPendingRoles :many
-- Open invitations that pre-assign roles (§4.2): a review over everything
-- lists each once, for the admins.
SELECT p.id FROM pending_users p
WHERE p.status = 'pending' AND EXISTS (SELECT 1 FROM pending_role_assignments r WHERE r.pending_user_id = p.id)
ORDER BY p.email_normalised;


-- name: ReviewDataGrants :many
-- The data grants in force with their source's owners, who review them
-- (spec §8.1).
SELECT g.id, g.user_id, g.source_id, s.owner_user_ids FROM data_access_grants g
JOIN data_sources s ON s.id = g.source_id
WHERE g.revoked_at IS NULL AND g.expires_at > now() ORDER BY s.name, g.approved_at;

-- name: RevokeReviewedDataGrant :execrows
UPDATE data_access_grants SET revoked_at = now(), revoked_by = sqlc.narg(revoked_by)::uuid
WHERE id::text = @id::text AND revoked_at IS NULL AND expires_at > now();

-- name: ReviewFirmSites :many
-- Sites shared firm-wide that are older than the given time.
SELECT id, owner_id FROM sites
WHERE ended_at IS NULL AND exposure = 'firm' AND (expires_at IS NULL OR expires_at > now())
  AND created_at < @before
ORDER BY name;

-- name: ReviewTeamTemplates :many
-- The team templates of the groups a campaign reviews, each with the author of
-- its newest version (spec §12.16, §13.3).
SELECT DISTINCT ON (id) id, owner_group_id, author_id FROM templates
WHERE scope = 'team' AND deleted_at IS NULL AND (sqlc.narg(groups)::uuid[] IS NULL OR owner_group_id = ANY (sqlc.narg(groups)::uuid[]))
ORDER BY id, built_at DESC, version DESC;

-- name: HoldsRolesThrough :one
-- Whether the person holds the roles given to this group.
SELECT EXISTS (SELECT 1 FROM role_groups_of(@person::uuid) AS g WHERE g = @group_id::uuid);
