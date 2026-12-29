-- Groups, what an organization asks of its hosts, and its log.

-- changes goes up when the members, their names, the groups, or the policy change, so that those who wait hear of it.
-- logged is the ID of the last entry in the log. Each organization counts for itself: with one counter for all, the gaps
-- would tell how much happens in the others.
ALTER TABLE organizations ADD COLUMN changes bigint NOT NULL DEFAULT 1, ADD COLUMN logged bigint NOT NULL DEFAULT 0;

CREATE TABLE groups (
  org  text NOT NULL REFERENCES organizations ON DELETE CASCADE,
  id   text NOT NULL,
  name text NOT NULL,
  PRIMARY KEY (org, id)
);
CREATE UNIQUE INDEX ON groups (org, lower(name));

-- Whoever changes this must also raise the generation of the member, see package revocation.
CREATE TABLE group_members (
  org      text NOT NULL,
  group_id text NOT NULL,
  member   text NOT NULL,
  PRIMARY KEY (org, group_id, member),
  FOREIGN KEY (org, group_id) REFERENCES groups ON DELETE CASCADE,
  FOREIGN KEY (org, member) REFERENCES members (org, id) ON DELETE CASCADE
);
CREATE INDEX ON group_members (org, member);

-- Like shares, with everybody who is in the group at the time that somebody asks.
CREATE TABLE group_shares (
  org      text NOT NULL,
  device   text NOT NULL,
  group_id text NOT NULL,
  project  text NOT NULL,
  PRIMARY KEY (org, device, group_id, project),
  FOREIGN KEY (org, device) REFERENCES hosts ON DELETE CASCADE,
  FOREIGN KEY (org, group_id) REFERENCES groups ON DELETE CASCADE
);
CREATE INDEX ON group_shares (org, group_id);

-- Without a row, there is no limit.
CREATE TABLE policies (
  org            text PRIMARY KEY REFERENCES organizations ON DELETE CASCADE,
  max_role       text NOT NULL CHECK (max_role IN ('', 'viewer', 'proposer', 'full')),
  max_days       int NOT NULL CHECK (max_days BETWEEN 0 AND 3650),
  confirm_agents boolean NOT NULL
);

-- What has happened, with the names as they were then. The API cannot write into it, only call the functions below.
CREATE TABLE log (
  org     text NOT NULL REFERENCES organizations ON DELETE CASCADE,
  id      bigint NOT NULL,
  time    timestamptz NOT NULL DEFAULT now(),
  added   timestamptz NOT NULL DEFAULT now(), -- a host can tell something later
  event   text NOT NULL,
  result  text NOT NULL,
  person  text NOT NULL DEFAULT '',
  email   text NOT NULL DEFAULT '',
  device  text NOT NULL DEFAULT '',
  host    text NOT NULL DEFAULT '',
  owner   text NOT NULL DEFAULT '',
  subject text NOT NULL DEFAULT '',
  project text NOT NULL DEFAULT '',
  role    text NOT NULL DEFAULT '',
  people  text[] NOT NULL DEFAULT '{}', -- the IDs of the persons who may see it, apart from Owners and Admins
  -- When a member goes: their ID, and which person that was. A host tells of the end of a connection after that.
  gone        text,
  gone_person text,
  -- What a host has told: which one, and its ID for that.
  host_device text,
  event_id    text,
  PRIMARY KEY (org, id),
  UNIQUE (org, host_device, event_id)
);
CREATE INDEX ON log (org, host_device, added) WHERE host_device IS NOT NULL;
CREATE INDEX ON log (org, gone) WHERE gone IS NOT NULL;
CREATE INDEX ON log (time);

CREATE FUNCTION my_groups(o text) RETURNS SETOF text LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT group_id FROM group_members WHERE org = o AND member = me_in(o) $$;
CREATE FUNCTION manages(o text) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT EXISTS (SELECT FROM members WHERE org = o AND person = scope('person') AND role IN ('owner', 'admin')) $$;

-- The projects of a host that a member may use, also through a group. Nobody is a guest on a computer of their own. This is
-- not a SECURITY DEFINER: when the API calls it, the policies hold, and the functions below that call it see everything.
CREATE FUNCTION shared_with(o text, d text, m text) RETURNS SETOF text LANGUAGE sql STABLE SET search_path = public, pg_temp AS $$
  SELECT x.project FROM (
    SELECT s.project FROM shares s WHERE s.org = o AND s.device = d AND s.member = m
    UNION SELECT s.project FROM group_shares s JOIN group_members g ON g.org = s.org AND g.group_id = s.group_id WHERE s.org = o AND s.device = d AND g.member = m
  ) x WHERE EXISTS (SELECT FROM hosts h WHERE h.org = o AND h.device = d AND h.member <> m)
$$;
CREATE OR REPLACE FUNCTION shared_with_me(o text, d text) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT EXISTS (SELECT FROM shared_with(o, d, me_in(o))) $$;

-- As in 003.sql, but with groups.
CREATE OR REPLACE FUNCTION relay_refuses(list jsonb, most bigint) RETURNS SETOF int LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT x.n::int - 1 FROM jsonb_array_elements(list) WITH ORDINALITY x (c, n)
  WHERE NOT EXISTS (
    SELECT FROM organizations o JOIN hosts h ON h.org = o.id JOIN devices d ON d.id = h.device
    WHERE o.id = x.c->>'org' AND NOT o.review AND NOT o.confirm AND h.device = x.c->>'host' AND h.relay AND d.revoked IS NULL
      AND (x.c->>'client' = '' OR EXISTS (
        SELECT FROM devices e JOIN members m ON m.person = e.person AND m.org = o.id
        WHERE e.id = x.c->>'client' AND e.revoked IS NULL AND EXISTS (SELECT FROM shared_with(o.id, h.device, m.id))))
      AND (most = 0 OR most > (SELECT coalesce(sum(u.bytes), 0) FROM relay_usage u WHERE u.org = o.id AND u.day >= date_trunc('month', now() AT TIME ZONE 'UTC')::date)))
$$;

ALTER TABLE groups        ENABLE ROW LEVEL SECURITY;
ALTER TABLE group_members ENABLE ROW LEVEL SECURITY;
ALTER TABLE group_shares  ENABLE ROW LEVEL SECURITY;
ALTER TABLE policies      ENABLE ROW LEVEL SECURITY;
ALTER TABLE log           ENABLE ROW LEVEL SECURITY;

CREATE POLICY see    ON groups FOR SELECT USING (org IN (SELECT my_orgs()));
CREATE POLICY add    ON groups FOR INSERT WITH CHECK (here(org));
CREATE POLICY change ON groups FOR UPDATE USING (here(org));
CREATE POLICY remove ON groups FOR DELETE USING (here(org));

CREATE POLICY see    ON group_members FOR SELECT USING (org IN (SELECT my_orgs()));
CREATE POLICY add    ON group_members FOR INSERT WITH CHECK (here(org));
CREATE POLICY remove ON group_members FOR DELETE USING (here(org));

CREATE POLICY see    ON group_shares FOR SELECT USING (org IN (SELECT my_orgs()) AND (group_id IN (SELECT my_groups(org)) OR my_host(org, device)));
CREATE POLICY add    ON group_shares FOR INSERT WITH CHECK (here(org) AND my_host(org, device));
CREATE POLICY remove ON group_shares FOR DELETE USING (here(org) AND my_host(org, device));

CREATE POLICY see    ON policies FOR SELECT USING (org IN (SELECT my_orgs()));
CREATE POLICY add    ON policies FOR INSERT WITH CHECK (here(org));
CREATE POLICY change ON policies FOR UPDATE USING (here(org));

-- Each SELECT here runs once for a query, and not for each entry.
CREATE POLICY see ON log FOR SELECT USING (org = (SELECT scope('org')) AND (SELECT here(scope('org')))
  AND ((SELECT manages(scope('org'))) OR (SELECT scope('person')) = ANY (people)));

-- One entry about what the person of this transaction does, with a device of theirs. An operator only writes about what an
-- operator does. The fields of e are in package orgs.
CREATE FUNCTION write_log(o text, dev text, e jsonb) RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE n bigint;
BEGIN
  IF (o IN (SELECT my_orgs()) OR appoints(o) OR e->>'event' = 'restore-confirm' AND is_operator()) IS NOT TRUE THEN
    RAISE insufficient_privilege;
  END IF;
  -- Nobody else writes into this log until the transaction ends, so the IDs are in the order in which others see them.
  UPDATE organizations SET logged = logged + 1 WHERE id = o RETURNING logged INTO n;
  INSERT INTO log (org, id, event, result, person, email, device, subject, role, people, gone, gone_person)
    SELECT o, n, e->>'event', e->>'result', p.name, p.email, coalesce(d.name, ''), e->>'subject', e->>'role',
      ARRAY(SELECT p.id UNION SELECT jsonb_array_elements_text(e->'people')), e->>'gone', e->>'gone_person'
    FROM persons p LEFT JOIN devices d ON d.id = dev AND d.person = p.id WHERE p.id = scope('person');
END $$;

-- What a host tells about its guests. The host and its owner are the ones of this transaction, whatever the list says. It
-- returns false if the host has told more than most in a day.
CREATE FUNCTION write_host_log(o text, dev text, list jsonb, most int) RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE n bigint; k bigint; h record;
BEGIN
  SELECT d.name, p.id AS owner_id, p.name AS owner INTO h FROM devices d JOIN persons p ON p.id = d.person WHERE d.id = dev AND d.person = scope('person') AND d.revoked IS NULL;
  IF NOT FOUND OR NOT here(o) THEN RAISE insufficient_privilege; END IF;
  SELECT logged INTO n FROM organizations WHERE id = o FOR NO KEY UPDATE;
  INSERT INTO log (org, id, time, event, result, person, email, device, host, owner, project, role, people, host_device, event_id)
    SELECT o, n + row_number() OVER (ORDER BY f.i), (f.e->>'time')::timestamptz, f.e->>'event', f.e->>'result', coalesce(p.name, ''), coalesce(p.email, ''), coalesce(d.name, ''),
      h.name, h.owner, coalesce(f.e->>'project', ''), coalesce(f.e->>'role', ''), array_remove(ARRAY[h.owner_id, p.id], NULL), dev, f.e->>'id'
    FROM (SELECT DISTINCT ON (x.e->>'id') x.e, x.i FROM jsonb_array_elements(list) WITH ORDINALITY x (e, i)
      WHERE NOT EXISTS (SELECT FROM log l WHERE l.org = o AND l.host_device = dev AND l.event_id = x.e->>'id') ORDER BY x.e->>'id', x.i) f
    -- Whoever is not in this organization, and was not, has no name here.
    LEFT JOIN persons p ON p.id = coalesce((SELECT m.person FROM members m WHERE m.org = o AND m.id = f.e->>'member'),
      (SELECT l.gone_person FROM log l WHERE l.org = o AND l.gone = f.e->>'member' LIMIT 1))
    LEFT JOIN devices d ON d.id = f.e->>'device' AND d.person = p.id;
  GET DIAGNOSTICS k = ROW_COUNT;
  UPDATE organizations SET logged = logged + k WHERE id = o;
  RETURN (SELECT count(*) FROM log l WHERE l.org = o AND l.host_device = dev AND l.added > now() - interval '1 day') <= most;
END $$;

-- Removes some of the entries that are too old, and returns how many. days is never 0, which would be all of them.
CREATE FUNCTION forget_log(days int, most int) RETURNS bigint LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
  WITH x AS (DELETE FROM log WHERE (org, id) IN (SELECT org, id FROM log WHERE time < now() - make_interval(days => least(days, 36500)) AND days > 0 ORDER BY time LIMIT most FOR UPDATE SKIP LOCKED) RETURNING 1)
  SELECT count(*) FROM x
$$;

-- What every member of an organization hears of. Once for each statement: a group can have many members.
CREATE FUNCTION changed() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  UPDATE organizations SET changes = changes + 1 WHERE id IN (SELECT org FROM x);
  RETURN NULL;
END $$;
CREATE TRIGGER added   AFTER INSERT ON members       REFERENCING NEW TABLE AS x FOR EACH STATEMENT EXECUTE FUNCTION changed();
CREATE TRIGGER changed AFTER UPDATE ON members       REFERENCING NEW TABLE AS x FOR EACH STATEMENT EXECUTE FUNCTION changed();
CREATE TRIGGER removed AFTER DELETE ON members       REFERENCING OLD TABLE AS x FOR EACH STATEMENT EXECUTE FUNCTION changed();
CREATE TRIGGER added   AFTER INSERT ON groups        REFERENCING NEW TABLE AS x FOR EACH STATEMENT EXECUTE FUNCTION changed();
CREATE TRIGGER changed AFTER UPDATE ON groups        REFERENCING NEW TABLE AS x FOR EACH STATEMENT EXECUTE FUNCTION changed();
CREATE TRIGGER removed AFTER DELETE ON groups        REFERENCING OLD TABLE AS x FOR EACH STATEMENT EXECUTE FUNCTION changed();
CREATE TRIGGER added   AFTER INSERT ON group_members REFERENCING NEW TABLE AS x FOR EACH STATEMENT EXECUTE FUNCTION changed();
CREATE TRIGGER removed AFTER DELETE ON group_members REFERENCING OLD TABLE AS x FOR EACH STATEMENT EXECUTE FUNCTION changed();
CREATE TRIGGER added   AFTER INSERT ON policies      REFERENCING NEW TABLE AS x FOR EACH STATEMENT EXECUTE FUNCTION changed();
CREATE TRIGGER changed AFTER UPDATE ON policies      REFERENCING NEW TABLE AS x FOR EACH STATEMENT EXECUTE FUNCTION changed();

-- Somebody has another name or address at the provider now.
CREATE FUNCTION renamed() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  -- In the order of their IDs, as everywhere, so that two of these never wait for each other.
  PERFORM FROM organizations WHERE id IN (SELECT org FROM members WHERE person = NEW.id) ORDER BY id FOR NO KEY UPDATE;
  UPDATE organizations SET changes = changes + 1 WHERE id IN (SELECT org FROM members WHERE person = NEW.id);
  RETURN NULL;
END $$;
CREATE TRIGGER renamed AFTER UPDATE OF name, email ON persons FOR EACH ROW WHEN ((OLD.name, OLD.email) IS DISTINCT FROM (NEW.name, NEW.email)) EXECUTE FUNCTION renamed();

DROP TRIGGER tell ON organizations;
CREATE TRIGGER tell AFTER DELETE OR UPDATE OF epoch, number, root, review, confirm, changes ON organizations FOR EACH ROW EXECUTE FUNCTION tell();
CREATE TRIGGER tell AFTER INSERT OR DELETE ON group_shares FOR EACH ROW EXECUTE FUNCTION tell();
