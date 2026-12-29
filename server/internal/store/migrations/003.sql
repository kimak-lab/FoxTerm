-- Connections over the internet, through the relay. It has no access to the database: the API answers for it.

ALTER TABLE hosts ADD COLUMN relay boolean NOT NULL DEFAULT false; -- the owner allows it

-- How much the relay has copied, in both directions, for whoever pays for that.
CREATE TABLE relay_usage (
  org   text NOT NULL REFERENCES organizations ON DELETE CASCADE,
  day   date NOT NULL,
  bytes bigint NOT NULL,
  PRIMARY KEY (org, day)
);
ALTER TABLE relay_usage ENABLE ROW LEVEL SECURITY;
CREATE POLICY see ON relay_usage FOR SELECT USING (is_operator());

-- Which of these connections may not be, by their place in the list, from 0. Each has an org, a host, and a client, which
-- is empty for the connection of the host itself. most is how much an organization may use in a month, or 0.
CREATE FUNCTION relay_refuses(list jsonb, most bigint) RETURNS SETOF int LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT x.n::int - 1 FROM jsonb_array_elements(list) WITH ORDINALITY x (c, n)
  WHERE NOT EXISTS (
    SELECT FROM organizations o JOIN hosts h ON h.org = o.id JOIN devices d ON d.id = h.device
    WHERE o.id = x.c->>'org' AND NOT o.review AND NOT o.confirm AND h.device = x.c->>'host' AND h.relay AND d.revoked IS NULL
      AND (x.c->>'client' = '' OR EXISTS (
        SELECT FROM devices e JOIN members m ON m.person = e.person AND m.org = o.id JOIN shares s ON s.org = o.id AND s.device = h.device AND s.member = m.id
        WHERE e.id = x.c->>'client' AND e.revoked IS NULL))
      AND (most = 0 OR most > (SELECT coalesce(sum(u.bytes), 0) FROM relay_usage u WHERE u.org = o.id AND u.day >= date_trunc('month', now() AT TIME ZONE 'UTC')::date)))
$$;

CREATE FUNCTION relay_used(more jsonb) RETURNS void LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
  INSERT INTO relay_usage AS u (org, day, bytes) SELECT m.key, (now() AT TIME ZONE 'UTC')::date, m.value::bigint FROM jsonb_each_text(more) m
    WHERE m.value::bigint > 0 AND EXISTS (SELECT FROM organizations WHERE id = m.key)
  ON CONFLICT (org, day) DO UPDATE SET bytes = u.bytes + excluded.bytes
$$;
