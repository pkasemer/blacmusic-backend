-- When each release was featured: a new pick leads the featured row for its first two days, after which the picks
-- take turns.
ALTER TABLE albums ADD COLUMN featured_at timestamptz;
UPDATE albums al SET featured_at = (SELECT max(l.at) FROM admin_audit_log l WHERE l.action = 'release.feature' AND l.target_id = al.id)
WHERE al.featured_position IS NOT NULL;
