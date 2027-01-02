-- The bots of each person, for all of their computers. No member of their organizations can see them. Whoever runs the server can
-- read them in here.

-- change is the highest one in the tables below. tag is another one after a backup was restored. alone is since when the person is
-- in no organization.
CREATE TABLE bot_owners (
  person text PRIMARY KEY REFERENCES persons ON DELETE CASCADE,
  change bigint NOT NULL DEFAULT 0,
  size   bigint NOT NULL DEFAULT 0,
  tag    text NOT NULL DEFAULT replace(gen_random_uuid()::text, '-', ''),
  alone  timestamptz
);

-- What was deleted keeps its row, without anything that somebody has written: other computers have to hear of it. body is an
-- object in JSON, which the server does not look into. It is text, because jsonb does not take every character.
CREATE TABLE bots (
  person text NOT NULL REFERENCES bot_owners ON DELETE CASCADE,
  id     text NOT NULL,
  body   text NOT NULL,
  change bigint NOT NULL,
  gone   boolean NOT NULL DEFAULT false,
  PRIMARY KEY (person, id)
);
CREATE INDEX ON bots (person, change);

-- device is the one that holds the chat, or empty. It is no reference, so that nothing depends on a device that was removed.
CREATE TABLE bot_chats (
  person text NOT NULL,
  id     text NOT NULL,
  bot    text NOT NULL,
  body   text NOT NULL,
  device text NOT NULL,
  busy   boolean NOT NULL DEFAULT false,
  heard  timestamptz NOT NULL DEFAULT now(), -- when that device has last said something about it
  change bigint NOT NULL,
  gone   boolean NOT NULL DEFAULT false,
  PRIMARY KEY (person, id),
  FOREIGN KEY (person, bot) REFERENCES bots ON DELETE CASCADE
);
CREATE INDEX ON bot_chats (person, change);
CREATE INDEX ON bot_chats (person, bot);

-- device is the one that has sent it last.
CREATE TABLE bot_items (
  person text NOT NULL,
  chat   text NOT NULL,
  id     int NOT NULL,
  body   text NOT NULL,
  device text NOT NULL,
  change bigint NOT NULL,
  PRIMARY KEY (person, chat, id),
  FOREIGN KEY (person, chat) REFERENCES bot_chats ON DELETE CASCADE
);
CREATE INDEX ON bot_items (person, chat, change);

ALTER TABLE bot_owners ENABLE ROW LEVEL SECURITY;
ALTER TABLE bots       ENABLE ROW LEVEL SECURITY;
ALTER TABLE bot_chats  ENABLE ROW LEVEL SECURITY;
ALTER TABLE bot_items  ENABLE ROW LEVEL SECURITY;

CREATE POLICY own ON bot_owners USING (person = (SELECT scope('person')));
CREATE POLICY own ON bots       USING (person = (SELECT scope('person')));
CREATE POLICY own ON bot_chats  USING (person = (SELECT scope('person')));
CREATE POLICY own ON bot_items  USING (person = (SELECT scope('person')));

-- Wakes the other computers of the person.
CREATE FUNCTION tell_person() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
  PERFORM pg_notify('foxterm', CASE WHEN TG_OP = 'DELETE' THEN OLD.person ELSE NEW.person END);
  RETURN NULL;
END $$;
CREATE TRIGGER tell AFTER DELETE OR UPDATE OF change, tag ON bot_owners FOR EACH ROW EXECUTE FUNCTION tell_person();

-- Removes everything of people who are in no organization for 30 days. Their computers keep what they have.
CREATE FUNCTION forget_bots() RETURNS void LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
  UPDATE bot_owners o SET alone = CASE WHEN o.alone IS NULL THEN now() END
    WHERE (o.alone IS NULL) <> EXISTS (SELECT FROM members m WHERE m.person = o.person);
  DELETE FROM bot_owners WHERE alone < now() - interval '30 days';
$$;

-- Whether somebody has signed out this device, or has removed it. Only who has its key can ask.
CREATE FUNCTION was_revoked(d text) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT EXISTS (SELECT FROM devices WHERE id = d AND revoked IS NOT NULL) $$;
