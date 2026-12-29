-- Certificates, and the computers that share something.

-- After a restore, an operator confirms the Owners too: one who was removed after the backup is an Owner again.
ALTER TABLE organizations ADD COLUMN confirm boolean NOT NULL DEFAULT false;

ALTER TABLE organizations ADD COLUMN statement bytea; -- what the key before root says about root, see package cert

ALTER TABLE invitations ADD COLUMN inviter text REFERENCES persons ON DELETE SET NULL; -- what they have sent ends with them

ALTER TABLE members ADD UNIQUE (org, id);

CREATE TABLE hosts (
  org       text NOT NULL,
  device    text NOT NULL REFERENCES devices ON DELETE CASCADE,
  member    text NOT NULL,
  addresses text[] NOT NULL,
  port      int NOT NULL,
  PRIMARY KEY (org, device),
  FOREIGN KEY (org, member) REFERENCES members (org, id) ON DELETE CASCADE
);
CREATE INDEX ON hosts (device);

-- Which projects of a host somebody may see, by their IDs. Only the host decides about that: this is so that they find it.
CREATE TABLE shares (
  org     text NOT NULL,
  device  text NOT NULL,
  member  text NOT NULL,
  project text NOT NULL,
  PRIMARY KEY (org, device, member, project),
  FOREIGN KEY (org, device) REFERENCES hosts ON DELETE CASCADE,
  FOREIGN KEY (org, member) REFERENCES members (org, id) ON DELETE CASCADE
);
CREATE INDEX ON shares (org, member);

CREATE FUNCTION me_in(o text) RETURNS text LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT id FROM members WHERE org = o AND person = scope('person') $$;
CREATE FUNCTION my_host(o text, d text) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT EXISTS (SELECT FROM hosts WHERE org = o AND device = d AND member = me_in(o)) $$;
CREATE FUNCTION shared_with_me(o text, d text) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT EXISTS (SELECT FROM shares WHERE org = o AND device = d AND member = me_in(o)) $$;

ALTER TABLE hosts  ENABLE ROW LEVEL SECURITY;
ALTER TABLE shares ENABLE ROW LEVEL SECURITY;

-- Neither a member without a share nor an Admin sees which computers and projects there are.
CREATE POLICY see    ON hosts FOR SELECT USING (org IN (SELECT my_orgs()) AND (member = me_in(org) OR shared_with_me(org, device)));
CREATE POLICY add    ON hosts FOR INSERT WITH CHECK (here(org) AND member = me_in(org) AND device IN (SELECT id FROM devices WHERE person = scope('person') AND revoked IS NULL));
CREATE POLICY change ON hosts FOR UPDATE USING (here(org) AND member = me_in(org));
CREATE POLICY remove ON hosts FOR DELETE USING (org IN (SELECT my_orgs()) AND member = me_in(org));

CREATE POLICY see    ON shares FOR SELECT USING (org IN (SELECT my_orgs()) AND (member = me_in(org) OR my_host(org, device)));
CREATE POLICY add    ON shares FOR INSERT WITH CHECK (here(org) AND my_host(org, device));
CREATE POLICY remove ON shares FOR DELETE USING (here(org) AND my_host(org, device));

-- Otherwise an operator does not see who is in an organization, and changes nothing there.
CREATE FUNCTION restored_owners(o text) RETURNS TABLE (name text, email text) LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT p.name, p.email FROM organizations g JOIN members m ON m.org = g.id JOIN persons p ON p.id = m.person
     WHERE g.id = o AND g.confirm AND m.role = 'owner' AND is_operator() ORDER BY lower(p.name), p.id $$;
CREATE FUNCTION confirm_owners(o text) RETURNS boolean LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ WITH x AS (UPDATE organizations SET confirm = false WHERE id = o AND confirm AND NOT review AND is_operator() RETURNING 1) SELECT EXISTS (SELECT FROM x) $$;

-- After a restore, a list that a host still has can say that a device was revoked. It is then signed out for good, although
-- it is not the device of who brings the list.
CREATE FUNCTION end_revoked_devices(o text) RETURNS void LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ UPDATE devices SET revoked = now(), token = NULL WHERE here(o) AND revoked IS NULL
     AND id IN (SELECT id FROM revoked WHERE org = o AND kind = 'device') AND person IN (SELECT person FROM members WHERE org = o) $$;

-- The API tells those who wait that something may be different. The message only has an ID.
CREATE FUNCTION tell() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE r jsonb := to_jsonb(CASE WHEN TG_OP = 'DELETE' THEN OLD ELSE NEW END);
BEGIN
  PERFORM pg_notify('foxterm', CASE WHEN TG_TABLE_NAME = 'organizations' THEN r->>'id' ELSE r->>'org' END);
  IF TG_TABLE_NAME = 'members' THEN PERFORM pg_notify('foxterm', r->>'person'); END IF;
  RETURN NULL;
END $$;
CREATE TRIGGER tell AFTER DELETE OR UPDATE OF epoch, number, root, review, confirm ON organizations FOR EACH ROW EXECUTE FUNCTION tell();
CREATE TRIGGER tell AFTER INSERT OR DELETE ON members FOR EACH ROW EXECUTE FUNCTION tell();
CREATE TRIGGER tell AFTER INSERT OR UPDATE OR DELETE ON hosts FOR EACH ROW EXECUTE FUNCTION tell();
CREATE TRIGGER tell AFTER INSERT OR DELETE ON shares FOR EACH ROW EXECUTE FUNCTION tell();
