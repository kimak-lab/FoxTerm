-- Members and groups that come from the directory of a company, which calls the API over SCIM. See package scim.
--
-- The directory never writes who is a member. It says who may be one, and connect_directory below decides with the same rules
-- as an invitation. The API has no right to write the column member itself.

-- There is a row as long as an Owner has turned it on. Everything that only the directory knows ends with it.
CREATE TABLE directories (
  org    text PRIMARY KEY REFERENCES organizations ON DELETE CASCADE,
  token  text,                                       -- the hash of it. There is none after a restore
  maker  text REFERENCES persons ON DELETE SET NULL, -- the Owner who has made the token, and so knows it
  since  timestamptz NOT NULL DEFAULT now(),
  called timestamptz,
  -- How much the directory has written into the log on this day.
  day    date NOT NULL DEFAULT current_date,
  noted  int NOT NULL DEFAULT 0
);

CREATE TABLE directory_users (
  org       text NOT NULL REFERENCES directories ON DELETE CASCADE,
  id        text NOT NULL,
  user_name text NOT NULL,
  external  text NOT NULL DEFAULT '',
  email     text NOT NULL DEFAULT '', -- as the directory writes it, or empty if user_name is the address
  address   text NOT NULL,            -- what somebody who signs in is compared with, folded
  display   text NOT NULL DEFAULT '',
  given     text NOT NULL DEFAULT '',
  family    text NOT NULL DEFAULT '',
  active    boolean NOT NULL,
  member    text,                     -- who this is, once they have joined
  gone      boolean NOT NULL DEFAULT false, -- they have left or were removed since. Signing in does not bring them back
  waiting   text REFERENCES persons ON DELETE SET NULL, -- who has signed in without a verified address
  waits     text,                                       -- the ID of this waiting, so that an Admin lets in the one that they have seen
  refused   text[] NOT NULL DEFAULT '{}',               -- the persons that an Admin did not let in
  created   timestamptz NOT NULL DEFAULT now(),
  changed   timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (org, id),
  UNIQUE (org, address),
  UNIQUE (org, member),
  FOREIGN KEY (org, member) REFERENCES members (org, id)
);
CREATE UNIQUE INDEX ON directory_users (org, lower(user_name));
CREATE INDEX ON directory_users (address);

-- When the provider has said last what the address of somebody is. An address can belong to somebody else after a while.
ALTER TABLE persons ADD confirmed timestamptz NOT NULL DEFAULT now();

-- Which groups are from the directory.
CREATE TABLE directory_groups (
  org      text NOT NULL REFERENCES directories ON DELETE CASCADE,
  id       text NOT NULL,
  external text NOT NULL DEFAULT '',
  created  timestamptz NOT NULL DEFAULT now(),
  changed  timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (org, id),
  FOREIGN KEY (org, id) REFERENCES groups ON DELETE CASCADE
);

-- Also those who are no members yet. group_members has the others.
CREATE TABLE directory_group_members (
  org      text NOT NULL,
  group_id text NOT NULL,
  user_id  text NOT NULL,
  PRIMARY KEY (org, group_id, user_id),
  FOREIGN KEY (org, group_id) REFERENCES directory_groups ON DELETE CASCADE,
  FOREIGN KEY (org, user_id) REFERENCES directory_users ON DELETE CASCADE
);
CREATE INDEX ON directory_group_members (org, user_id);

-- The same as email() in package orgs: some other letters look the same after lower(), and belong to somebody else.
CREATE FUNCTION folded(address text) RETURNS text LANGUAGE sql IMMUTABLE SET search_path = pg_catalog AS
  $$ SELECT translate(btrim(address), 'ABCDEFGHIJKLMNOPQRSTUVWXYZ', 'abcdefghijklmnopqrstuvwxyz') $$;

-- The organization of this transaction, if it has the token of the directory there.
CREATE FUNCTION directed() RETURNS text LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT org FROM directories WHERE org = scope('org') AND token = scope('directory') $$;
CREATE FUNCTION owns(o text) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT EXISTS (SELECT FROM members WHERE org = o AND person = scope('person') AND role = 'owner') $$;
CREATE FUNCTION role_of(o text, m text) RETURNS text LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT role FROM members WHERE org = o AND id = m $$;
-- The API compares it itself, in constant time. It is only a hash.
CREATE FUNCTION directory_token(o text) RETURNS text LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT token FROM directories WHERE org = o $$;
CREATE FUNCTION directory_called() RETURNS void LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ UPDATE directories SET called = now() WHERE org = directed() AND (called IS NULL OR called < now() - interval '1 minute') $$;

-- The organizations whose directory knows the address of whoever is signing in, and has nobody for it yet.
CREATE FUNCTION promises() RETURNS SETOF text LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT u.org FROM directory_users u JOIN persons p ON p.id = scope('person') WHERE u.address = folded(p.email) AND u.active AND u.member IS NULL $$;
-- Only a verified address lets somebody in, and only as a member.
CREATE FUNCTION promised(o text) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT EXISTS (SELECT FROM directory_users u JOIN persons p ON p.id = scope('person')
     WHERE u.org = o AND u.address = folded(p.email) AND p.verified AND u.active AND NOT u.gone AND u.member IS NULL AND NOT p.id = ANY (u.refused)) $$;

-- Whoever signs in without a verified address waits for an Admin. The first one stays, as with an invitation.
CREATE FUNCTION wait_for_directory(o text, w text) RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  PERFORM FROM organizations WHERE id = o FOR NO KEY UPDATE; -- first, as everywhere, so that nobody waits for each other
  UPDATE directory_users u SET waiting = p.id, waits = w FROM persons p WHERE p.id = scope('person') AND NOT p.verified AND u.org = o AND u.address = folded(p.email)
    AND u.active AND NOT u.gone AND u.member IS NULL AND u.waiting IS NULL AND NOT p.id = ANY (u.refused) AND me_in(o) IS NULL;
  IF FOUND THEN UPDATE organizations SET changes = changes + 1 WHERE id = o; END IF;
END $$;

-- Says which member a user of the directory is, and gives them their groups. It needs the same address, verified, or an Admin
-- who lets in the one who waits. Either the user is known, or the person. again is for one who was removed before, and is
-- a member now because somebody has decided that. leaves is for one who goes: then it is enough that they had the address once.
-- It returns nothing if it did not connect anybody.
CREATE FUNCTION connect_directory(o text, u text, p text, again boolean, leaves boolean) RETURNS TABLE (connected text, who text, added bigint) LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE d record; n bigint;
BEGIN
  IF (o IN (SELECT my_orgs()) OR o = directed()) IS NOT TRUE OR u IS NULL AND p IS NULL THEN RAISE insufficient_privilege; END IF;
  SELECT x.id, min(m.id) AS member, min(m.person) AS person INTO d FROM directory_users x JOIN members m ON m.org = x.org JOIN persons q ON q.id = m.person
    WHERE x.org = o AND x.active AND x.member IS NULL AND (again OR NOT x.gone) AND (u IS NULL OR x.id = u) AND (p IS NULL OR q.id = p)
      AND (q.verified AND folded(q.email) = x.address AND (leaves OR q.confirmed > now() - interval '90 days') OR manages(o) AND x.id = u AND q.id = p AND x.waiting = p)
      AND NOT EXISTS (SELECT FROM directory_users y WHERE y.org = o AND y.member = m.id)
    GROUP BY x.id HAVING count(*) = 1; -- with two accounts for one address, nobody knows which one it is
  IF NOT FOUND THEN RETURN; END IF;
  UPDATE directory_users x SET member = d.member, waiting = NULL, gone = false WHERE x.org = o AND x.id = d.id AND x.active AND x.member IS NULL AND (again OR NOT x.gone);
  IF NOT FOUND THEN RETURN; END IF;
  INSERT INTO group_members (org, group_id, member) SELECT g.org, g.group_id, d.member FROM directory_group_members g WHERE g.org = o AND g.user_id = d.id ON CONFLICT DO NOTHING;
  GET DIAGNOSTICS n = ROW_COUNT;
  RETURN QUERY SELECT d.member, d.person, n;
END $$;

-- However a member goes, the directory does not bring them back by itself.
CREATE FUNCTION leave_directory() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  UPDATE directory_users SET member = NULL, gone = true WHERE org = OLD.org AND member = OLD.id;
  RETURN OLD;
END $$;
CREATE TRIGGER leave BEFORE DELETE ON members FOR EACH ROW EXECUTE FUNCTION leave_directory();

-- With a directory, an organization can have thousands of members. So these policies say the same as before, but look once for a
-- query and not for each row, which took seconds. Those who have to decide also see who waits because of the directory.
CREATE FUNCTION known() RETURNS SETOF text LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT person FROM members WHERE org = scope('org') AND here(scope('org')) UNION SELECT waiting FROM invitations WHERE org = scope('org') AND here(scope('org')) AND waiting IS NOT NULL
     UNION SELECT waiting FROM directory_users WHERE org = scope('org') AND here(scope('org')) AND manages(scope('org')) AND waiting IS NOT NULL $$;
ALTER POLICY see ON persons USING (id = scope('person') OR login = scope('login') OR id IN (SELECT known()));
ALTER POLICY see ON devices USING (person = scope('person') OR token = scope('token') OR person IN (SELECT known()));
DROP FUNCTION knows(text);
ALTER POLICY see    ON members USING (person = scope('person') OR org = (SELECT scope('org')) AND (SELECT here(scope('org'))));
ALTER POLICY change ON members USING (org = (SELECT scope('org')) AND (SELECT here(scope('org'))));
ALTER POLICY add    ON group_members WITH CHECK (org = (SELECT scope('org')) AND (SELECT here(scope('org'))));
ALTER POLICY remove ON group_members USING (org = (SELECT scope('org')) AND (SELECT here(scope('org'))));

ALTER TABLE directories             ENABLE ROW LEVEL SECURITY;
ALTER TABLE directory_users         ENABLE ROW LEVEL SECURITY;
ALTER TABLE directory_groups        ENABLE ROW LEVEL SECURITY;
ALTER TABLE directory_group_members ENABLE ROW LEVEL SECURITY;

CREATE POLICY own       ON directories USING (here(org) AND owns(org));
CREATE POLICY directory ON directories FOR SELECT USING (org = (SELECT directed()));

-- Each SELECT here runs once for a query, and not for each row.
CREATE POLICY see       ON directory_users FOR SELECT USING (org = (SELECT scope('org')) AND (SELECT here(scope('org'))) AND (SELECT manages(scope('org'))));
CREATE POLICY change    ON directory_users FOR UPDATE USING (org = (SELECT scope('org')) AND (SELECT here(scope('org'))) AND (SELECT manages(scope('org'))));
CREATE POLICY directory ON directory_users USING (org = (SELECT directed()));

CREATE POLICY see       ON directory_groups FOR SELECT USING (org IN (SELECT my_orgs()));
CREATE POLICY directory ON directory_groups USING (org = (SELECT directed()));

CREATE POLICY directory ON directory_group_members USING (org = (SELECT directed()));

-- What the directory may do with the rest. It never adds a member, never changes a role, never removes an Owner, and does
-- not see or change the groups that were made in FoxTerm.
CREATE POLICY promised ON members FOR INSERT WITH CHECK (person = scope('person') AND role = 'member' AND promised(org));

CREATE POLICY directory_see    ON organizations FOR SELECT USING (id = (SELECT directed()));
CREATE POLICY directory_change ON organizations FOR UPDATE USING (id = (SELECT directed()));

CREATE POLICY directory_see    ON members FOR SELECT USING (org = (SELECT directed()));
CREATE POLICY directory_change ON members FOR UPDATE USING (org = (SELECT directed())) WITH CHECK (org = (SELECT directed()) AND role = role_of(org, id));
CREATE POLICY directory_remove ON members FOR DELETE USING (org = (SELECT directed()) AND role <> 'owner');

CREATE POLICY directory_see ON persons FOR SELECT USING (id IN (SELECT m.person FROM members m WHERE m.org = (SELECT directed())));

CREATE POLICY directory_see    ON invitations FOR SELECT USING (org = (SELECT directed())); -- what somebody has invited others with ends with them
CREATE POLICY directory_remove ON invitations FOR DELETE USING (org = (SELECT directed()));

CREATE POLICY directory ON revoked USING (org = (SELECT directed()));

CREATE POLICY directory_see    ON groups FOR SELECT USING (org = (SELECT directed()) AND id IN (SELECT g.id FROM directory_groups g WHERE g.org = (SELECT directed())));
CREATE POLICY directory_add    ON groups FOR INSERT WITH CHECK (org = (SELECT directed()));
CREATE POLICY directory_change ON groups FOR UPDATE USING (org = (SELECT directed()) AND id IN (SELECT g.id FROM directory_groups g WHERE g.org = (SELECT directed())));
CREATE POLICY directory_remove ON groups FOR DELETE USING (org = (SELECT directed()) AND id IN (SELECT g.id FROM directory_groups g WHERE g.org = (SELECT directed())));

CREATE POLICY directory_see    ON group_members FOR SELECT USING (org = (SELECT directed())); -- all, to count them
CREATE POLICY directory_add    ON group_members FOR INSERT WITH CHECK (org = (SELECT directed()) AND group_id IN (SELECT g.id FROM directory_groups g WHERE g.org = (SELECT directed())));
CREATE POLICY directory_remove ON group_members FOR DELETE USING (org = (SELECT directed()) AND group_id IN (SELECT g.id FROM directory_groups g WHERE g.org = (SELECT directed())));

-- Like write_log, for what the directory does. once leaves it out if there was the same in the last day: a directory tries again
-- and again.
CREATE FUNCTION write_directory_log(o text, e jsonb, once boolean) RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE n bigint;
BEGIN
  IF (o = directed()) IS NOT TRUE THEN RAISE insufficient_privilege; END IF;
  IF once AND EXISTS (SELECT FROM log l WHERE l.org = o AND l.time > now() - interval '1 day' AND l.event = e->>'event' AND l.subject = e->>'subject') THEN RETURN; END IF;
  UPDATE organizations SET logged = logged + 1 WHERE id = o RETURNING logged INTO n;
  UPDATE directories SET noted = CASE WHEN day = current_date THEN noted + 1 ELSE 1 END, day = current_date WHERE org = o;
  INSERT INTO log (org, id, event, result, person, subject, role, people, gone, gone_person)
    VALUES (o, n, e->>'event', e->>'result', 'the directory', e->>'subject', e->>'role', ARRAY(SELECT jsonb_array_elements_text(e->'people')), e->>'gone', e->>'gone_person');
END $$;

-- Which groups can be changed is different then.
CREATE TRIGGER added   AFTER INSERT ON directories REFERENCING NEW TABLE AS x FOR EACH STATEMENT EXECUTE FUNCTION changed();
CREATE TRIGGER removed AFTER DELETE ON directories REFERENCING OLD TABLE AS x FOR EACH STATEMENT EXECUTE FUNCTION changed();
