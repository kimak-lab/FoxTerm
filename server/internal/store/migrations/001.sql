-- The tables belong to the role that migrates. The API has another role, which only sees what a request may see: package
-- store sets foxterm.* for each transaction, and the policies below compare with that. So a forgotten WHERE does not show
-- the data of another organization. It does not help against somebody who can run any SQL.
--
-- Every UNIQUE and every reference between tables of an organization has org in it. Otherwise an error could tell that
-- something exists in another one.

CREATE TABLE persons (
  id       text PRIMARY KEY,
  login    text NOT NULL UNIQUE, -- the provider and its ID for the person, which never changes, unlike the email address
  name     text NOT NULL,
  email    text NOT NULL,
  verified boolean NOT NULL,     -- whether the provider says that the address is theirs
  created  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE devices (
  id      text PRIMARY KEY, -- the thumbprint of its key
  person  text NOT NULL REFERENCES persons ON DELETE CASCADE,
  name    text NOT NULL,
  system  text NOT NULL,
  token   text UNIQUE,      -- the hash of it
  added   timestamptz NOT NULL DEFAULT now(),
  seen    timestamptz NOT NULL DEFAULT now(),
  revoked timestamptz       -- the row stays, so that the key can never sign in again
);
CREATE INDEX ON devices (person);

CREATE TABLE operators (person text PRIMARY KEY REFERENCES persons ON DELETE CASCADE, since timestamptz NOT NULL DEFAULT now());

-- One row. The API cannot read it.
CREATE TABLE claim (one boolean PRIMARY KEY DEFAULT true CHECK (one), code text, claimed timestamptz);
INSERT INTO claim DEFAULT VALUES;

CREATE TABLE organizations (
  id      text PRIMARY KEY,
  name    text NOT NULL,
  root    bytea NOT NULL,  -- the certificate that hosts and clients check the others with
  created timestamptz NOT NULL DEFAULT now(),
  epoch   bigint NOT NULL DEFAULT 1,
  number  bigint NOT NULL DEFAULT 1,
  signed  jsonb,           -- the newest list of revocations that the signer has signed
  signed_epoch  bigint NOT NULL DEFAULT 0,
  signed_number bigint NOT NULL DEFAULT 0,
  -- Set when a backup was restored: whoever was removed after it is in again. There are no new certificates until an Owner
  -- has looked at the members.
  review boolean NOT NULL DEFAULT false
);

CREATE TABLE members (
  id         text PRIMARY KEY, -- a new one each time that a person joins, so that old grants on hosts do not come back
  org        text NOT NULL REFERENCES organizations ON DELETE CASCADE,
  person     text NOT NULL REFERENCES persons,
  role       text NOT NULL CHECK (role IN ('owner', 'admin', 'member')),
  generation bigint NOT NULL DEFAULT 1,
  joined     timestamptz NOT NULL DEFAULT now(),
  UNIQUE (org, person)
);
CREATE INDEX ON members (person);

CREATE TABLE invitations (
  id      text PRIMARY KEY,
  org     text NOT NULL REFERENCES organizations ON DELETE CASCADE,
  email   text NOT NULL,
  role    text NOT NULL CHECK (role IN ('owner', 'admin', 'member')),
  secret  text NOT NULL UNIQUE, -- the hash of it
  created timestamptz NOT NULL DEFAULT now(),
  expires timestamptz NOT NULL,
  waiting text REFERENCES persons ON DELETE SET NULL -- who has opened it without a verified address
);
CREATE INDEX ON invitations (org);

CREATE TABLE revoked (
  org        text NOT NULL REFERENCES organizations ON DELETE CASCADE,
  kind       text NOT NULL CHECK (kind IN ('member', 'device')),
  id         text NOT NULL,
  generation bigint NOT NULL,
  until      timestamptz NOT NULL, -- by then every certificate of theirs has ended
  PRIMARY KEY (org, kind, id)
);

-- What a transaction says about itself. After one that has set it, a setting is empty instead of missing.
CREATE FUNCTION scope(name text) RETURNS text LANGUAGE sql STABLE SET search_path = pg_catalog AS
  $$ SELECT nullif(current_setting('foxterm.' || name, true), '') $$;

-- These run as the owner of the tables, whom the policies do not hold back. Otherwise the policy of members would have to
-- ask itself.
CREATE FUNCTION my_orgs() RETURNS SETOF text LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT org FROM members WHERE person = scope('person') $$;
CREATE FUNCTION here(org text) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT coalesce(org = scope('org'), false) AND org IN (SELECT my_orgs()) $$;
CREATE FUNCTION is_operator() RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT EXISTS (SELECT FROM operators WHERE person = scope('person')) $$;
-- An operator appoints the first Owner, and has nothing to say in an organization that has members.
CREATE FUNCTION appoints(o text) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT coalesce(o = scope('org'), false) AND is_operator() AND NOT EXISTS (SELECT FROM members WHERE org = o) $$;
-- Whoever has the secret of an invitation may join, once.
CREATE FUNCTION invited(o text, r text) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT EXISTS (SELECT FROM invitations WHERE org = o AND role = coalesce(r, role) AND secret = scope('invitation') AND expires > now()) $$;
-- People see each other if they are in the organization that this is about, or wait to join it.
CREATE FUNCTION knows(p text) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT here(scope('org')) AND (EXISTS (SELECT FROM members WHERE org = scope('org') AND person = p)
     OR EXISTS (SELECT FROM invitations WHERE org = scope('org') AND waiting = p)) $$;

-- The first operator has the code from the log of the server.
CREATE FUNCTION claimable() RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT EXISTS (SELECT FROM claim WHERE claimed IS NULL) $$;
CREATE FUNCTION set_claim_code(hash text) RETURNS boolean LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ WITH x AS (UPDATE claim SET code = hash WHERE claimed IS NULL RETURNING 1) SELECT EXISTS (SELECT FROM x) $$;
CREATE FUNCTION claim_operator(hash text) RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF scope('person') IS NULL THEN RETURN false; END IF;
  UPDATE claim SET claimed = now(), code = NULL WHERE claimed IS NULL AND code = hash;
  IF NOT FOUND THEN RETURN false; END IF;
  INSERT INTO operators (person) VALUES (scope('person'));
  RETURN true;
END $$;

ALTER TABLE persons       ENABLE ROW LEVEL SECURITY;
ALTER TABLE devices       ENABLE ROW LEVEL SECURITY;
ALTER TABLE operators     ENABLE ROW LEVEL SECURITY;
ALTER TABLE claim         ENABLE ROW LEVEL SECURITY;
ALTER TABLE organizations ENABLE ROW LEVEL SECURITY;
ALTER TABLE members       ENABLE ROW LEVEL SECURITY;
ALTER TABLE invitations   ENABLE ROW LEVEL SECURITY;
ALTER TABLE revoked       ENABLE ROW LEVEL SECURITY;

CREATE POLICY see    ON persons FOR SELECT USING (id = scope('person') OR login = scope('login') OR knows(id));
CREATE POLICY add    ON persons FOR INSERT WITH CHECK (login = scope('login'));
CREATE POLICY change ON persons FOR UPDATE USING (login = scope('login'));

CREATE POLICY see    ON devices FOR SELECT USING (person = scope('person') OR token = scope('token') OR knows(person));
CREATE POLICY add    ON devices FOR INSERT WITH CHECK (person = scope('person'));
CREATE POLICY change ON devices FOR UPDATE USING (person = scope('person'));

CREATE POLICY see ON operators FOR SELECT USING (person = scope('person'));

CREATE POLICY see    ON organizations FOR SELECT USING (id IN (SELECT my_orgs()) OR is_operator() OR invited(id, NULL));
CREATE POLICY add    ON organizations FOR INSERT WITH CHECK (is_operator());
CREATE POLICY change ON organizations FOR UPDATE USING (id IN (SELECT my_orgs()));
CREATE POLICY remove ON organizations FOR DELETE USING (here(id));

CREATE POLICY see    ON members FOR SELECT USING (person = scope('person') OR here(org));
CREATE POLICY add    ON members FOR INSERT WITH CHECK (here(org) OR person = scope('person') AND invited(org, role));
CREATE POLICY change ON members FOR UPDATE USING (here(org));
CREATE POLICY remove ON members FOR DELETE USING (here(org));

CREATE POLICY see    ON invitations FOR SELECT USING (here(org) OR appoints(org) OR secret = scope('invitation'));
CREATE POLICY add    ON invitations FOR INSERT WITH CHECK (here(org) OR appoints(org) AND role = 'owner');
-- The first who waits stays: an Admin must let in the person that they have seen.
CREATE POLICY change ON invitations FOR UPDATE USING (secret = scope('invitation') AND waiting IS NULL) WITH CHECK (waiting = scope('person'));
CREATE POLICY remove ON invitations FOR DELETE USING (here(org) OR appoints(org) OR secret = scope('invitation'));

-- Somebody who revokes a device of their own does so in all of their organizations at once.
CREATE POLICY own ON revoked USING (org IN (SELECT my_orgs()));
