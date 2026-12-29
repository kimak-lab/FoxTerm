-- Screens, and the other computers of the same person.

ALTER TABLE hosts ADD COLUMN own boolean NOT NULL DEFAULT false; -- the owner's other computers may come through the relay
ALTER TABLE policies ADD COLUMN no_screens boolean NOT NULL DEFAULT false;

-- As in 004.sql, but with those. They have to belong to the same person, whatever is shared.
CREATE OR REPLACE FUNCTION relay_refuses(list jsonb, most bigint) RETURNS SETOF int LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT x.n::int - 1 FROM jsonb_array_elements(list) WITH ORDINALITY x (c, n)
  WHERE NOT EXISTS (
    SELECT FROM organizations o JOIN hosts h ON h.org = o.id JOIN devices d ON d.id = h.device
    WHERE o.id = x.c->>'org' AND NOT o.review AND NOT o.confirm AND h.device = x.c->>'host' AND (h.relay OR h.own) AND d.revoked IS NULL
      AND (x.c->>'client' = '' OR EXISTS (
        SELECT FROM devices e JOIN members m ON m.person = e.person AND m.org = o.id
        WHERE e.id = x.c->>'client' AND e.revoked IS NULL
          AND (h.relay AND EXISTS (SELECT FROM shared_with(o.id, h.device, m.id)) OR h.own AND m.id = h.member AND e.person = d.person AND e.id <> d.id)))
      AND (most = 0 OR most > (SELECT coalesce(sum(u.bytes), 0) FROM relay_usage u WHERE u.org = o.id AND u.day >= date_trunc('month', now() AT TIME ZONE 'UTC')::date)))
$$;
