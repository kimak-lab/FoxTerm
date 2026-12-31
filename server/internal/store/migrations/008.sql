-- The wiki of an organization. Whoever runs the server can read it in here.

-- wiki is the last WikiPage.Change. wiki_tag is another one after a backup was restored, because the numbers begin again at
-- an older one then.
ALTER TABLE organizations ADD COLUMN wiki bigint NOT NULL DEFAULT 0, ADD COLUMN wiki_size bigint NOT NULL DEFAULT 0,
  ADD COLUMN wiki_tag text NOT NULL DEFAULT replace(gen_random_uuid()::text, '-', '');

-- A page that is gone for good keeps its row, without anything that somebody has written: other computers have to hear of it.
CREATE TABLE wiki_pages (
  org      text NOT NULL REFERENCES organizations ON DELETE CASCADE,
  id       text NOT NULL,
  parent   text,
  place    double precision NOT NULL,
  title    text NOT NULL,
  body     text NOT NULL,
  revision bigint NOT NULL DEFAULT 0,
  change   bigint NOT NULL,
  edited   timestamptz NOT NULL DEFAULT now(),
  editor   text NOT NULL DEFAULT '',
  agent    text NOT NULL DEFAULT '',
  deleted      timestamptz,
  deleted_by   text NOT NULL DEFAULT '',
  deleted_with text, -- the page that was deleted, which can be this one
  gone     boolean NOT NULL DEFAULT false,
  PRIMARY KEY (org, id),
  FOREIGN KEY (org, parent) REFERENCES wiki_pages
);
CREATE UNIQUE INDEX ON wiki_pages (org, change);
CREATE INDEX ON wiki_pages (org, parent);
CREATE INDEX ON wiki_pages (deleted) WHERE deleted IS NOT NULL AND NOT gone;

-- person is the ID of who has written it, and editor their name then. size is what counts for the limit.
CREATE TABLE wiki_revisions (
  org    text NOT NULL,
  page   text NOT NULL,
  number bigint NOT NULL,
  time   timestamptz NOT NULL DEFAULT now(),
  person text NOT NULL,
  editor text NOT NULL,
  agent  text NOT NULL DEFAULT '',
  title  text NOT NULL,
  body   text NOT NULL,
  size   int NOT NULL,
  gone   boolean NOT NULL DEFAULT false,
  PRIMARY KEY (org, page, number),
  FOREIGN KEY (org, page) REFERENCES wiki_pages ON DELETE CASCADE
);

ALTER TABLE wiki_pages     ENABLE ROW LEVEL SECURITY;
ALTER TABLE wiki_revisions ENABLE ROW LEVEL SECURITY;

CREATE POLICY see    ON wiki_pages FOR SELECT USING (org = (SELECT scope('org')) AND (SELECT here(scope('org'))));
CREATE POLICY add    ON wiki_pages FOR INSERT WITH CHECK (here(org));
CREATE POLICY change ON wiki_pages FOR UPDATE USING (here(org) AND NOT gone);
CREATE POLICY see    ON wiki_revisions FOR SELECT USING (org = (SELECT scope('org')) AND (SELECT here(scope('org'))));

-- Keeps what a page is now as its next revision, written by the person of this transaction. The API cannot write one itself, so
-- nobody can write as somebody else.
CREATE FUNCTION write_wiki(o text, p text, by_agent text) RETURNS bigint LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE n bigint; bytes int; who text;
BEGIN
  SELECT name INTO who FROM persons WHERE id = scope('person');
  IF who IS NULL OR NOT here(o) THEN RAISE insufficient_privilege; END IF;
  UPDATE wiki_pages SET revision = revision + 1, edited = now(), editor = who, agent = by_agent WHERE org = o AND id = p AND deleted IS NULL
    RETURNING revision, octet_length(title) + octet_length(body) + 200 INTO n, bytes;
  IF n IS NULL THEN RAISE insufficient_privilege; END IF;
  INSERT INTO wiki_revisions (org, page, number, person, editor, agent, title, body, size)
    SELECT o, p, n, scope('person'), who, by_agent, title, body, bytes FROM wiki_pages WHERE org = o AND id = p;
  UPDATE organizations SET wiki_size = wiki_size + bytes WHERE id = o;
  RETURN n;
END $$;

-- Removes pages in the trash for good, and returns how many. Anybody may do that with those that are there for 30 days. Only an
-- Owner or Admin may with others.
CREATE FUNCTION wipe_wiki(o text, pages text[]) RETURNS bigint LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE list text[]; may boolean := coalesce(here(o) AND manages(o), false); last bigint;
BEGIN
  SELECT wiki INTO last FROM organizations WHERE id = o FOR UPDATE;
  SELECT array_agg(id ORDER BY id) INTO list FROM wiki_pages
    WHERE org = o AND id = ANY (pages) AND deleted IS NOT NULL AND NOT gone AND (may OR deleted < now() - interval '30 days');
  IF list IS NULL THEN RETURN 0; END IF;
  DELETE FROM wiki_revisions WHERE org = o AND page = ANY (list);
  UPDATE wiki_pages w SET gone = true, title = '', body = '', editor = '', agent = '', deleted_by = '', parent = NULL, change = last + x.n
    FROM unnest(list) WITH ORDINALITY x (id, n) WHERE w.org = o AND w.id = x.id;
  UPDATE organizations SET wiki = last + cardinality(list), wiki_size = (SELECT coalesce(sum(size), 0) FROM wiki_revisions WHERE org = o) WHERE id = o;
  RETURN cardinality(list);
END $$;

-- Does that in one organization with everything that is old enough. It returns 0 once there is nothing left.
CREATE FUNCTION empty_wiki_trash() RETURNS bigint LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT coalesce((SELECT wipe_wiki(x.org, array_agg(x.id)) FROM (
    SELECT org, id FROM wiki_pages WHERE deleted < now() - interval '30 days' AND NOT gone ORDER BY org LIMIT 1000) x GROUP BY x.org ORDER BY x.org LIMIT 1), 0)
$$;

-- Removes the text of an old revision for good, for one with a password in it. It returns false if there is none, or if it is
-- what the page says now.
CREATE FUNCTION wipe_wiki_revision(o text, p text, n bigint) RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE bytes int;
BEGIN
  IF (here(o) AND manages(o)) IS NOT TRUE THEN RAISE insufficient_privilege; END IF;
  SELECT r.size INTO bytes FROM wiki_revisions r JOIN wiki_pages w ON w.org = r.org AND w.id = r.page
    WHERE r.org = o AND r.page = p AND r.number = n AND NOT r.gone AND w.revision <> n FOR UPDATE OF r;
  IF bytes IS NULL THEN RETURN false; END IF;
  UPDATE wiki_revisions SET title = '', body = '', size = 0, gone = true WHERE org = o AND page = p AND number = n;
  UPDATE organizations SET wiki_size = wiki_size - bytes WHERE id = o;
  RETURN true;
END $$;

-- Keeps agents from the wiki.
ALTER TABLE policies ADD COLUMN no_wiki_agents boolean NOT NULL DEFAULT false;

DROP TRIGGER tell ON organizations;
CREATE TRIGGER tell AFTER DELETE OR UPDATE OF epoch, number, root, review, confirm, changes, wiki, wiki_tag ON organizations FOR EACH ROW EXECUTE FUNCTION tell();
