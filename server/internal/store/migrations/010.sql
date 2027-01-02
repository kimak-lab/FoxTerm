-- The boards of an organization. Whoever runs the server can read them in here.

-- board is the last change in any of the tables below, see api.BoardChanges. board_tag is another one after a backup was
-- restored, as wiki_tag.
ALTER TABLE organizations ADD COLUMN board bigint NOT NULL DEFAULT 0, ADD COLUMN board_size bigint NOT NULL DEFAULT 0,
  ADD COLUMN board_tag text NOT NULL DEFAULT replace(gen_random_uuid()::text, '-', '');

-- What is gone for good keeps its row in boards, issues, comments, and images, without anything that somebody has written: other
-- computers have to hear of it. next is the number of the next issue, so that no number comes back.
CREATE TABLE boards (
  org    text NOT NULL REFERENCES organizations ON DELETE CASCADE,
  id     text NOT NULL,
  key    text NOT NULL,
  name   text NOT NULL,
  next   bigint NOT NULL DEFAULT 1,
  change bigint NOT NULL,
  gone   boolean NOT NULL DEFAULT false,
  PRIMARY KEY (org, id)
);
CREATE UNIQUE INDEX ON boards (org, key) WHERE NOT gone;
CREATE UNIQUE INDEX ON boards (org, change);

-- most is api.BoardColumn.Limit.
CREATE TABLE board_columns (
  org   text NOT NULL,
  board text NOT NULL,
  id    text NOT NULL,
  name  text NOT NULL,
  kind  text NOT NULL,
  most  int NOT NULL DEFAULT 0,
  place int NOT NULL,
  PRIMARY KEY (org, board, id),
  FOREIGN KEY (org, board) REFERENCES boards ON DELETE CASCADE
);
CREATE TABLE board_labels (
  org   text NOT NULL,
  board text NOT NULL,
  id    text NOT NULL,
  name  text NOT NULL,
  color text NOT NULL,
  PRIMARY KEY (org, board, id),
  FOREIGN KEY (org, board) REFERENCES boards ON DELETE CASCADE
);

-- assignee is no reference: whoever leaves keeps their issues, until somebody gives them to another one.
CREATE TABLE issues (
  org      text NOT NULL,
  id       text NOT NULL,
  board    text NOT NULL,
  number   bigint NOT NULL,
  kind     text NOT NULL,
  title    text NOT NULL,
  body     text NOT NULL,
  col      text,
  assignee      text NOT NULL DEFAULT '',
  assignee_name text NOT NULL DEFAULT '',
  priority text NOT NULL,
  points   int,
  epic     text,
  labels   text[] NOT NULL DEFAULT '{}',
  due      date,
  place    double precision NOT NULL,
  revision bigint NOT NULL DEFAULT 0,
  change   bigint NOT NULL,
  created  timestamptz NOT NULL DEFAULT now(),
  creator  text NOT NULL DEFAULT '',
  edited   timestamptz NOT NULL DEFAULT now(),
  editor   text NOT NULL DEFAULT '',
  agent    text NOT NULL DEFAULT '',
  done     timestamptz,
  deleted    timestamptz,
  deleted_by text NOT NULL DEFAULT '',
  gone     boolean NOT NULL DEFAULT false,
  PRIMARY KEY (org, id),
  UNIQUE (org, board, number),
  FOREIGN KEY (org, board) REFERENCES boards ON DELETE CASCADE,
  FOREIGN KEY (org, board, col) REFERENCES board_columns,
  FOREIGN KEY (org, epic) REFERENCES issues,
  CHECK (gone OR (kind = 'epic') = (col IS NULL))
);
CREATE UNIQUE INDEX ON issues (org, change);
CREATE INDEX ON issues (org, board, place);
CREATE INDEX ON issues (org, epic);
CREATE INDEX ON issues (deleted) WHERE deleted IS NOT NULL AND NOT gone;

CREATE TABLE issue_comments (
  org    text NOT NULL,
  id     text NOT NULL,
  issue  text NOT NULL,
  time   timestamptz NOT NULL DEFAULT now(),
  person text NOT NULL,
  author text NOT NULL,
  agent  text NOT NULL DEFAULT '',
  body   text NOT NULL,
  edited timestamptz,
  change bigint NOT NULL,
  deleted_by text NOT NULL DEFAULT '',
  gone   boolean NOT NULL DEFAULT false,
  PRIMARY KEY (org, id),
  FOREIGN KEY (org, issue) REFERENCES issues ON DELETE CASCADE
);
CREATE UNIQUE INDEX ON issue_comments (org, change);
CREATE INDEX ON issue_comments (org, issue);

-- An image comes before the text that has it. Until then, it has neither an issue nor a change, and nobody hears of it.
CREATE TABLE issue_images (
  org     text NOT NULL,
  id      text NOT NULL,
  board   text NOT NULL,
  issue   text,
  comment text,
  name    text NOT NULL,
  type    text NOT NULL,
  width   int NOT NULL,
  height  int NOT NULL,
  person  text NOT NULL,
  time    timestamptz NOT NULL DEFAULT now(),
  change  bigint,
  gone    boolean NOT NULL DEFAULT false,
  data    bytea NOT NULL,
  PRIMARY KEY (org, id),
  FOREIGN KEY (org, board) REFERENCES boards ON DELETE CASCADE,
  FOREIGN KEY (org, issue) REFERENCES issues ON DELETE CASCADE,
  FOREIGN KEY (org, comment) REFERENCES issue_comments ON DELETE CASCADE
);
-- It is an image already: nothing is won by making it smaller again.
ALTER TABLE issue_images ALTER COLUMN data SET STORAGE EXTERNAL;
CREATE UNIQUE INDEX ON issue_images (org, change);
CREATE INDEX ON issue_images (org, issue);
CREATE INDEX ON issue_images (org, comment);
CREATE INDEX ON issue_images (time) WHERE issue IS NULL;

-- Everything that somebody has changed. was and became are IDs where there is one, for reports, and the names are for people.
-- state is the kind of the column that an issue has come into. size is what counts for the limit.
CREATE TABLE issue_events (
  org    text NOT NULL,
  issue  text NOT NULL,
  number bigint NOT NULL,
  time   timestamptz NOT NULL DEFAULT now(),
  person text NOT NULL,
  name   text NOT NULL,
  agent  text NOT NULL DEFAULT '',
  part   text NOT NULL,
  was         text NOT NULL DEFAULT '',
  became      text NOT NULL DEFAULT '',
  was_name    text NOT NULL DEFAULT '',
  became_name text NOT NULL DEFAULT '',
  state       text NOT NULL DEFAULT '',
  revision bigint NOT NULL DEFAULT 0,
  title  text NOT NULL DEFAULT '',
  body   text NOT NULL DEFAULT '',
  size   int NOT NULL,
  PRIMARY KEY (org, issue, number),
  FOREIGN KEY (org, issue) REFERENCES issues ON DELETE CASCADE
);

ALTER TABLE boards         ENABLE ROW LEVEL SECURITY;
ALTER TABLE board_columns  ENABLE ROW LEVEL SECURITY;
ALTER TABLE board_labels   ENABLE ROW LEVEL SECURITY;
ALTER TABLE issues         ENABLE ROW LEVEL SECURITY;
ALTER TABLE issue_comments ENABLE ROW LEVEL SECURITY;
ALTER TABLE issue_images   ENABLE ROW LEVEL SECURITY;
ALTER TABLE issue_events   ENABLE ROW LEVEL SECURITY;

CREATE POLICY see    ON boards FOR SELECT USING (org = (SELECT scope('org')) AND (SELECT here(scope('org'))));
CREATE POLICY add    ON boards FOR INSERT WITH CHECK (here(org) AND manages(org));
CREATE POLICY change ON boards FOR UPDATE USING (here(org) AND NOT gone);
CREATE POLICY every  ON board_columns USING (org = (SELECT scope('org')) AND (SELECT here(scope('org'))));
CREATE POLICY every  ON board_labels USING (org = (SELECT scope('org')) AND (SELECT here(scope('org'))));
CREATE POLICY see    ON issues FOR SELECT USING (org = (SELECT scope('org')) AND (SELECT here(scope('org'))));
CREATE POLICY add    ON issues FOR INSERT WITH CHECK (here(org));
CREATE POLICY change ON issues FOR UPDATE USING (org = (SELECT scope('org')) AND (SELECT here(scope('org'))) AND NOT gone);
CREATE POLICY see    ON issue_comments FOR SELECT USING (org = (SELECT scope('org')) AND (SELECT here(scope('org'))));
CREATE POLICY see    ON issue_images FOR SELECT USING (org = (SELECT scope('org')) AND (SELECT here(scope('org'))));
CREATE POLICY see    ON issue_events FOR SELECT USING (org = (SELECT scope('org')) AND (SELECT here(scope('org'))));

-- Gives out n numbers for changes, and returns the first one. It also locks the organization.
CREATE FUNCTION next_board(o text, n bigint) RETURNS bigint LANGUAGE sql SET search_path = public, pg_temp AS
  $$ UPDATE organizations SET board = board + n WHERE id = o RETURNING board - n + 1 $$;

-- The name of the person of this transaction, if they are a member. Nothing below lets somebody write as another one.
CREATE FUNCTION writer(o text) RETURNS text LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE who text;
BEGIN
  SELECT name INTO who FROM persons WHERE id = scope('person');
  IF who IS NULL OR NOT here(o) THEN RAISE insufficient_privilege; END IF;
  RETURN who;
END $$;

-- Writes down what was done with an issue. After created and text, its title and body are its next revision, which it returns.
CREATE FUNCTION write_issue(o text, i text, by_agent text, what text, old text, new text, old_name text, new_name text, now_in text) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE who text := writer(o); said boolean := what IN ('created', 'text'); x issues; bytes int;
BEGIN
  UPDATE issues SET revision = revision + said::int, edited = now(), editor = who, agent = by_agent, creator = CASE WHEN what = 'created' THEN who ELSE creator END
    WHERE org = o AND id = i AND NOT gone RETURNING * INTO x;
  IF x.id IS NULL THEN RAISE insufficient_privilege; END IF;
  bytes := 200 + CASE WHEN said THEN octet_length(x.title) + octet_length(x.body) ELSE 0 END;
  INSERT INTO issue_events (org, issue, number, person, name, agent, part, was, became, was_name, became_name, state, revision, title, body, size)
    VALUES (o, i, (SELECT coalesce(max(number), 0) + 1 FROM issue_events WHERE org = o AND issue = i), scope('person'), who, by_agent, what, old, new, old_name, new_name, now_in,
      CASE WHEN said THEN x.revision ELSE 0 END, CASE WHEN said THEN x.title ELSE '' END, CASE WHEN said THEN x.body ELSE '' END, bytes);
  UPDATE organizations SET board_size = board_size + bytes WHERE id = o;
  RETURN x.revision;
END $$;

-- Moves everything in a column into another one, also what is in the trash.
CREATE FUNCTION empty_column(o text, b text, old text, new text) RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE who text := writer(o); list text[]; first bigint; x board_columns; y board_columns;
BEGIN
  IF NOT manages(o) THEN RAISE insufficient_privilege; END IF;
  SELECT * INTO x FROM board_columns WHERE org = o AND board = b AND id = old;
  SELECT * INTO y FROM board_columns WHERE org = o AND board = b AND id = new;
  SELECT array_agg(id) INTO list FROM issues WHERE org = o AND board = b AND col = old;
  IF list IS NULL THEN RETURN; END IF;
  first := next_board(o, cardinality(list));
  UPDATE issues i SET col = new, change = first + l.n - 1, edited = now(), editor = who, agent = '', done = CASE WHEN y.kind = 'done' THEN coalesce(i.done, now()) END
    FROM unnest(list) WITH ORDINALITY l (id, n) WHERE i.org = o AND i.id = l.id;
  INSERT INTO issue_events (org, issue, number, person, name, part, was, became, was_name, became_name, state, size)
    SELECT o, l, (SELECT coalesce(max(number), 0) + 1 FROM issue_events WHERE org = o AND issue = l), scope('person'), who, 'column', old, new, x.name, y.name, y.kind, 200 FROM unnest(list) l;
  UPDATE organizations SET board_size = board_size + 200 * cardinality(list) WHERE id = o;
END $$;

CREATE FUNCTION write_comment(o text, i text, c text, by_agent text, said text) RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE who text := writer(o);
BEGIN
  IF NOT EXISTS (SELECT FROM issues WHERE org = o AND id = i AND deleted IS NULL) THEN RAISE insufficient_privilege; END IF;
  INSERT INTO issue_comments (org, id, issue, person, author, agent, body, change) VALUES (o, c, i, scope('person'), who, by_agent, said, next_board(o, 1));
  UPDATE organizations SET board_size = board_size + octet_length(said) + 200 WHERE id = o;
END $$;

-- Takes what images show, and their names.
CREATE FUNCTION drop_images(o text, list text[]) RETURNS void LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE bytes bigint; first bigint;
BEGIN
  SELECT sum(octet_length(data) + 200) INTO bytes FROM issue_images WHERE org = o AND id = ANY (list) AND NOT gone;
  IF bytes IS NULL THEN RETURN; END IF;
  first := next_board(o, cardinality(list));
  UPDATE issue_images m SET gone = true, name = '', type = '', width = 0, height = 0, person = '', data = '', change = first + l.n - 1
    FROM unnest(list) WITH ORDINALITY l (id, n) WHERE m.org = o AND m.id = l.id AND NOT m.gone;
  UPDATE organizations SET board_size = board_size - bytes WHERE id = o;
END $$;

-- Changes a comment of the person of this transaction. pictures are the images that it still has. It returns false for one of
-- somebody else.
CREATE FUNCTION edit_comment(o text, c text, said text, pictures text[]) RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE who text := writer(o); before int;
BEGIN
  SELECT octet_length(body) INTO before FROM issue_comments WHERE org = o AND id = c AND person = scope('person') AND NOT gone;
  IF before IS NULL THEN RETURN false; END IF;
  UPDATE issue_comments SET body = said, edited = now(), change = next_board(o, 1) WHERE org = o AND id = c;
  UPDATE organizations SET board_size = board_size + octet_length(said) - before WHERE id = o;
  PERFORM drop_images(o, (SELECT array_agg(id) FROM issue_images WHERE org = o AND comment = c AND NOT gone AND id <> ALL (pictures)));
  RETURN true;
END $$;

-- Removes what a comment says for good, with its images. Only an Owner or Admin may with one of somebody else.
CREATE FUNCTION wipe_comment(o text, c text) RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE who text := writer(o); before int;
BEGIN
  SELECT octet_length(body) INTO before FROM issue_comments WHERE org = o AND id = c AND (person = scope('person') OR manages(o)) AND NOT gone;
  IF before IS NULL THEN RETURN false; END IF;
  UPDATE issue_comments SET body = '', agent = '', edited = NULL, gone = true, deleted_by = who, change = next_board(o, 1) WHERE org = o AND id = c;
  UPDATE organizations SET board_size = board_size - before WHERE id = o;
  PERFORM drop_images(o, (SELECT array_agg(id) FROM issue_images WHERE org = o AND comment = c AND NOT gone));
  RETURN true;
END $$;

CREATE FUNCTION add_image(o text, b text, i text, called text, kind text, w int, h int, what bytea) RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE who text := writer(o);
BEGIN
  INSERT INTO issue_images (org, id, board, name, type, width, height, person, data) VALUES (o, i, b, called, kind, w, h, scope('person'), what);
  UPDATE organizations SET board_size = board_size + octet_length(what) + 200 WHERE id = o;
END $$;

-- Gives the images in a text to an issue, or to a comment of it. Only who has sent an image can use it, and only once. It returns
-- how many the issue has now.
CREATE FUNCTION use_images(o text, i text, c text, pictures text[]) RETURNS bigint LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE who text := writer(o); list text[]; first bigint;
BEGIN
  SELECT array_agg(m.id) INTO list FROM issue_images m JOIN issues s ON s.org = o AND s.id = i AND s.board = m.board
    WHERE m.org = o AND m.id = ANY (pictures) AND m.issue IS NULL AND m.person = scope('person');
  IF list IS NOT NULL THEN
    first := next_board(o, cardinality(list));
    UPDATE issue_images m SET issue = i, comment = nullif(c, ''), change = first + l.n - 1 FROM unnest(list) WITH ORDINALITY l (id, n) WHERE m.org = o AND m.id = l.id;
  END IF;
  RETURN (SELECT count(*) FROM issue_images WHERE org = o AND issue = i AND NOT gone);
END $$;

-- Removes what an image shows for good, for one with a password in it.
CREATE FUNCTION wipe_image(o text, i text) RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF (here(o) AND manages(o)) IS NOT TRUE THEN RAISE insufficient_privilege; END IF;
  IF NOT EXISTS (SELECT FROM issue_images WHERE org = o AND id = i AND issue IS NOT NULL AND NOT gone) THEN RETURN false; END IF;
  PERFORM drop_images(o, ARRAY[i]);
  RETURN true;
END $$;

-- Removes images that no text has after a day, in one organization. It returns 0 once there is nothing left.
CREATE FUNCTION forget_images() RETURNS bigint LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE o text; n bigint; bytes bigint;
BEGIN
  SELECT org INTO o FROM issue_images WHERE issue IS NULL AND time < now() - interval '24 hours' LIMIT 1;
  IF o IS NULL THEN RETURN 0; END IF;
  PERFORM FROM organizations WHERE id = o FOR UPDATE;
  WITH x AS (DELETE FROM issue_images WHERE org = o AND issue IS NULL AND time < now() - interval '24 hours' RETURNING octet_length(data) + 200 AS size)
    SELECT count(*), coalesce(sum(size), 0) INTO n, bytes FROM x;
  UPDATE organizations SET board_size = board_size - bytes WHERE id = o;
  RETURN n;
END $$;

-- What a computer has forgotten with an issue in the trash has to come again after the issue.
CREATE FUNCTION tell_again(o text, i text) RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE who text := writer(o); first bigint;
BEGIN
  first := next_board(o, (SELECT count(*) FROM issue_comments WHERE org = o AND issue = i));
  UPDATE issue_comments c SET change = first + x.n - 1 FROM (SELECT id, row_number() OVER (ORDER BY change) AS n FROM issue_comments WHERE org = o AND issue = i) x WHERE c.org = o AND c.id = x.id;
  first := next_board(o, (SELECT count(*) FROM issue_images WHERE org = o AND issue = i));
  UPDATE issue_images c SET change = first + x.n - 1 FROM (SELECT id, row_number() OVER (ORDER BY change) AS n FROM issue_images WHERE org = o AND issue = i) x WHERE c.org = o AND c.id = x.id;
END $$;

CREATE FUNCTION size_of_issues(o text, list text[]) RETURNS bigint LANGUAGE sql STABLE SET search_path = public, pg_temp AS $$
  SELECT (SELECT coalesce(sum(size), 0) FROM issue_events WHERE org = o AND issue = ANY (list)) + (SELECT coalesce(sum(octet_length(body) + 200), 0) FROM issue_comments WHERE org = o AND issue = ANY (list))
    + (SELECT coalesce(sum(octet_length(data) + 200), 0) FROM issue_images WHERE org = o AND issue = ANY (list) AND NOT gone)
$$;

-- Removes issues in the trash for good, as wipe_wiki does with pages.
CREATE FUNCTION wipe_issues(o text, which text[]) RETURNS bigint LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE list text[]; may boolean := coalesce(here(o) AND manages(o), false); first bigint; bytes bigint;
BEGIN
  PERFORM FROM organizations WHERE id = o FOR UPDATE;
  SELECT array_agg(id ORDER BY id) INTO list FROM issues WHERE org = o AND id = ANY (which) AND deleted IS NOT NULL AND NOT gone AND (may OR deleted < now() - interval '30 days');
  IF list IS NULL THEN RETURN 0; END IF;
  bytes := size_of_issues(o, list);
  DELETE FROM issue_events WHERE org = o AND issue = ANY (list);
  DELETE FROM issue_images WHERE org = o AND issue = ANY (list);
  DELETE FROM issue_comments WHERE org = o AND issue = ANY (list);
  first := next_board(o, cardinality(list));
  UPDATE issues i SET gone = true, title = '', body = '', col = NULL, assignee = '', assignee_name = '', points = NULL, epic = NULL, labels = '{}', due = NULL, done = NULL, creator = '', editor = '', agent = '', deleted_by = '',
    change = first + l.n - 1 FROM unnest(list) WITH ORDINALITY l (id, n) WHERE i.org = o AND i.id = l.id;
  UPDATE organizations SET board_size = board_size - bytes WHERE id = o;
  RETURN cardinality(list);
END $$;

CREATE FUNCTION empty_board_trash() RETURNS bigint LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT coalesce((SELECT wipe_issues(x.org, array_agg(x.id)) FROM (
    SELECT org, id FROM issues WHERE deleted < now() - interval '30 days' AND NOT gone ORDER BY org LIMIT 1000) x GROUP BY x.org ORDER BY x.org LIMIT 1), 0)
$$;

-- Removes a board for good, with everything in it. It returns how many issues that were, or nothing if there is no such board.
CREATE FUNCTION wipe_board(o text, b text) RETURNS bigint LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE list text[]; bytes bigint; unused bigint; n bigint;
BEGIN
  IF (here(o) AND manages(o)) IS NOT TRUE THEN RAISE insufficient_privilege; END IF;
  PERFORM FROM organizations WHERE id = o FOR UPDATE;
  IF NOT EXISTS (SELECT FROM boards WHERE org = o AND id = b AND NOT gone) THEN RETURN NULL; END IF;
  SELECT coalesce(array_agg(id), '{}'), count(*) FILTER (WHERE NOT gone) INTO list, n FROM issues WHERE org = o AND board = b;
  SELECT coalesce(sum(octet_length(data) + 200), 0) INTO unused FROM issue_images WHERE org = o AND board = b AND issue IS NULL;
  bytes := size_of_issues(o, list) + unused;
  DELETE FROM issue_images WHERE org = o AND board = b;
  UPDATE issues SET epic = NULL WHERE org = o AND board = b AND epic IS NOT NULL;
  DELETE FROM issues WHERE org = o AND board = b;
  DELETE FROM board_columns WHERE org = o AND board = b;
  DELETE FROM board_labels WHERE org = o AND board = b;
  UPDATE boards SET gone = true, key = '', name = '', change = next_board(o, 1) WHERE org = o AND id = b;
  UPDATE organizations SET board_size = board_size - bytes WHERE id = o;
  RETURN n;
END $$;

DROP TRIGGER tell ON organizations;
CREATE TRIGGER tell AFTER DELETE OR UPDATE OF epoch, number, root, review, confirm, changes, wiki, wiki_tag, board, board_tag ON organizations FOR EACH ROW EXECUTE FUNCTION tell();
