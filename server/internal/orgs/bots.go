package orgs

import (
	"bytes"
	"context"
	"encoding/json"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"foxterm/protocol/api"
	"foxterm/server/internal/store"
)

const (
	// botAnswer is how many bytes of bodies one answer has, with one more at most. See wikiAnswer.
	botAnswer = 2 << 20
	botRows   = 1000
	// botRow counts for each of them, besides its body.
	botRow = 200
)

var (
	errBotAlone  = fail(api.CodeForbidden, "You are in no organization on this server, so it does not keep your bots.")
	errBotFull   = fail(api.CodeFull, "There is no more room for your bots on this server. Delete chats that you do not need, or ask whoever runs the server to allow more.")
	errBotMany   = fail(api.CodeFull, "There can be at most %d bots and %d chats.", api.MaxBots, api.MaxBotChats)
	errBotMoved  = fail(api.CodeMoved, "The chat has moved to another computer.")
	errBotBusy   = fail(api.CodeBusy, "The bot still works in this chat on the other computer. Wait until it is done, or stop it there.")
	errBotSilent = fail(api.CodeSilent, "The bot has worked in this chat on the other computer, which does not answer anymore.")
)

// SetBotSize says how many bytes the bots of a person can have, with their chats, or 0. Call it before anything else.
func (s *Service) SetBotSize(most int64) { s.botSize = most }

// botOwner is the row that has to be locked before anything is changed, so that nobody sees a higher number of a change before a
// lower one.
type botOwner struct {
	change, size int64
	tag          string
}

func (o *botOwner) next() int64 { o.change++; return o.change }

func inOrganization(ctx context.Context, tx pgx.Tx, person string) error {
	var in bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM members WHERE person = $1)", person).Scan(&in); err != nil {
		return err
	} else if !in {
		return errBotAlone
	}
	return nil
}

// changeBots runs fn with the bots of the person locked. What fn adds to the size must fit.
func (s *Service) changeBots(ctx context.Context, w Who, fn func(tx pgx.Tx, o *botOwner) error) error {
	return s.store.In(ctx, store.Scope{Person: w.Person}, func(tx pgx.Tx) error {
		if err := inOrganization(ctx, tx, w.Person); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO bot_owners (person) VALUES ($1) ON CONFLICT DO NOTHING", w.Person); err != nil {
			return err
		}
		var o botOwner
		if err := tx.QueryRow(ctx, "SELECT change, size, tag FROM bot_owners WHERE person = $1 FOR UPDATE", w.Person).Scan(&o.change, &o.size, &o.tag); err != nil {
			return err
		}
		before := o
		if err := fn(tx, &o); err != nil {
			return err
		}
		if o.size > before.size && s.botSize > 0 && o.size > s.botSize {
			return errBotFull
		}
		if o == before {
			return nil
		}
		return one(tx.Exec(ctx, "UPDATE bot_owners SET change = $2, size = $3 WHERE person = $1", w.Person, o.change, o.size))
	})
}

// botBody reports whether something can be a body: an object, and not too long.
func botBody(body json.RawMessage, most int) bool {
	b := bytes.TrimSpace(body)
	return len(b) > 1 && b[0] == '{' && len(b) <= most && utf8.Valid(b) && json.Valid(b)
}

// botVersion is for Watch.
func botVersion(ctx context.Context, tx pgx.Tx, person string) (string, error) {
	var tag string
	var change int64
	err := tx.QueryRow(ctx, "SELECT tag, change FROM bot_owners WHERE person = $1", person).Scan(&tag, &change)
	return api.BotVersion(tag, change), missing(err, nil)
}

// Bots returns the bots and chats that have changed since after.
func (s *Service) Bots(ctx context.Context, w Who, after int64) (out api.BotChanges, err error) {
	out = api.BotChanges{Last: after, Bots: []api.Bot{}, Chats: []api.BotChat{}}
	err = s.store.In(ctx, store.Scope{Person: w.Person}, func(tx pgx.Tx) error {
		if err := inOrganization(ctx, tx, w.Person); err != nil {
			return err
		}
		if err := missing(tx.QueryRow(ctx, "SELECT tag FROM bot_owners WHERE person = $1", w.Person).Scan(&out.Tag), nil); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT x.chat, x.id, x.bot, x.body, x.busy, x.gone, x.change, x.device = $3, coalesce(d.name, '') FROM (
				SELECT false AS chat, id, '' AS bot, body, false AS busy, gone, change, '' AS device FROM bots WHERE person = $1 AND change > $2
				UNION ALL SELECT true, id, bot, body, busy, gone, change, device FROM bot_chats WHERE person = $1 AND change > $2
				ORDER BY change LIMIT $4) x
			LEFT JOIN devices d ON d.id = x.device AND x.device <> '' ORDER BY x.change`, w.Person, after, w.Device, botRows)
		if err != nil {
			return err
		}
		defer rows.Close()
		size, n := 0, 0
		for rows.Next() {
			var chat, busy, gone, mine bool
			var id, bot, body, name string
			if err := rows.Scan(&chat, &id, &bot, &body, &busy, &gone, &out.Last, &mine, &name); err != nil {
				return err
			}
			switch {
			case chat && gone:
				out.Chats = append(out.Chats, api.BotChat{ID: id, Change: out.Last, Deleted: true})
			case chat:
				out.Chats = append(out.Chats, api.BotChat{ID: id, Bot: bot, Body: json.RawMessage(body), Computer: name, Mine: mine, Busy: busy, Change: out.Last})
			case gone:
				out.Bots = append(out.Bots, api.Bot{ID: id, Change: out.Last, Deleted: true})
			default:
				out.Bots = append(out.Bots, api.Bot{ID: id, Body: json.RawMessage(body), Change: out.Last})
			}
			n++
			if size += len(body) + botRow; size > botAnswer {
				out.More = true
				return nil
			}
		}
		out.More = n == botRows
		return rows.Err()
	})
	return out, err
}

// SaveBot makes a bot, or changes one. Nobody gets back one that was deleted.
func (s *Service) SaveBot(ctx context.Context, w Who, id string, in api.SaveBot) error {
	if !api.WikiID(id) || !botBody(in.Body, api.MaxBotBody) {
		return errNoSense
	}
	return s.changeBots(ctx, w, func(tx pgx.Tx, o *botOwner) error {
		var gone bool
		var before string
		err := tx.QueryRow(ctx, "SELECT gone, body FROM bots WHERE person = $1 AND id = $2", w.Person, id).Scan(&gone, &before)
		switch {
		case err == pgx.ErrNoRows:
			var n int
			if err := tx.QueryRow(ctx, "SELECT count(*) FROM bots WHERE person = $1 AND NOT gone", w.Person).Scan(&n); err != nil {
				return err
			} else if n >= api.MaxBots {
				return errBotMany
			}
			o.size += botRow
		case err != nil:
			return err
		case gone:
			return errNotFound
		case before == string(in.Body):
			return nil
		}
		o.size += int64(len(in.Body) - len(before))
		_, err = tx.Exec(ctx, "INSERT INTO bots (person, id, body, change) VALUES ($1, $2, $3, $4) ON CONFLICT (person, id) DO UPDATE SET body = excluded.body, change = excluded.change",
			w.Person, id, string(in.Body), o.next())
		return err
	})
}

// DeleteBot deletes a bot with its chats, whichever computer holds them.
func (s *Service) DeleteBot(ctx context.Context, w Who, id string) error {
	return s.changeBots(ctx, w, func(tx pgx.Tx, o *botOwner) error {
		var size int64
		if err := tx.QueryRow(ctx, "UPDATE bots b SET gone = true, body = '', change = $3 FROM bots a WHERE b.person = $1 AND b.id = $2 AND NOT b.gone AND a.person = b.person AND a.id = b.id RETURNING octet_length(a.body)",
			w.Person, id, o.next()).Scan(&size); err != nil {
			return missing(err, errNotFound)
		}
		o.size -= size + botRow
		rows, err := tx.Query(ctx, "SELECT id FROM bot_chats WHERE person = $1 AND bot = $2 AND NOT gone", w.Person, id)
		if err != nil {
			return err
		}
		chats, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, chat := range chats {
			if err := deleteBotChat(ctx, tx, w, o, chat); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Service) DeleteBotChat(ctx context.Context, w Who, id string) error {
	return s.changeBots(ctx, w, func(tx pgx.Tx, o *botOwner) error { return deleteBotChat(ctx, tx, w, o, id) })
}

func deleteBotChat(ctx context.Context, tx pgx.Tx, w Who, o *botOwner, id string) error {
	var size int64
	if err := tx.QueryRow(ctx, "SELECT octet_length(body) + $3 + (SELECT coalesce(sum(octet_length(i.body) + $3), 0) FROM bot_items i WHERE i.person = $1 AND i.chat = $2) FROM bot_chats WHERE person = $1 AND id = $2 AND NOT gone",
		w.Person, id, botRow).Scan(&size); err != nil {
		return missing(err, errNotFound)
	}
	o.size -= size
	if _, err := tx.Exec(ctx, "DELETE FROM bot_items WHERE person = $1 AND chat = $2", w.Person, id); err != nil {
		return err
	}
	return one(tx.Exec(ctx, "UPDATE bot_chats SET gone = true, body = '', device = '', busy = false, change = $3 WHERE person = $1 AND id = $2", w.Person, id, o.next()))
}

// PushBotChat takes what the device that holds a chat has to say about it.
func (s *Service) PushBotChat(ctx context.Context, w Who, id string, in api.PushBotChat) (out api.BotMark, err error) {
	if !api.WikiID(id) || !api.WikiID(in.Bot) || !botBody(in.Body, api.MaxBotChatBody) || len(in.Items) > api.MaxBotBatch {
		return out, errNoSense
	}
	ids, bodies, seen := make([]int, len(in.Items)), make([]string, len(in.Items)), map[int]bool{}
	for n, i := range in.Items {
		if i.ID < 1 || i.ID > api.MaxBotItem || seen[i.ID] || !botBody(i.Body, api.MaxBotItemBody) {
			return out, errNoSense
		}
		ids[n], bodies[n], seen[i.ID] = i.ID, string(i.Body), true
	}
	err = s.changeBots(ctx, w, func(tx pgx.Tx, o *botOwner) error {
		var bot, before, device string
		var busy, gone bool
		err := tx.QueryRow(ctx, "SELECT bot, body, device, busy, gone, change FROM bot_chats WHERE person = $1 AND id = $2", w.Person, id).Scan(&bot, &before, &device, &busy, &gone, &out.Change)
		switch {
		case err == pgx.ErrNoRows:
			var there bool
			var n int
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM bots WHERE person = $1 AND id = $2 AND NOT gone), (SELECT count(*) FROM bot_chats WHERE person = $1 AND NOT gone)", w.Person, in.Bot).Scan(&there, &n); err != nil {
				return err
			} else if !there {
				return errNotFound
			} else if n >= api.MaxBotChats {
				return errBotMany
			}
			if _, err := tx.Exec(ctx, "INSERT INTO bot_chats (person, id, bot, body, device, change) VALUES ($1, $2, $3, '', $4, $5)", w.Person, id, in.Bot, w.Device, o.next()); err != nil {
				return err
			}
			o.size += botRow
		case err != nil:
			return err
		case gone:
			return errNotFound
		case bot != in.Bot:
			return errNoSense
		case device != "" && device != w.Device:
			return errBotMoved
		case len(in.Items) == 0 && before == string(in.Body) && busy == in.Busy && device == w.Device:
			// It only says that it is still there, which is no news for the others.
			return one(tx.Exec(ctx, "UPDATE bot_chats SET heard = now() WHERE person = $1 AND id = $2", w.Person, id))
		}
		if len(ids) > 0 {
			var old int64
			if err := tx.QueryRow(ctx, "SELECT coalesce(sum(octet_length(body) + $4), 0) FROM bot_items WHERE person = $1 AND chat = $2 AND id = ANY ($3)", w.Person, id, ids, botRow).Scan(&old); err != nil {
				return err
			}
			o.size -= old
			for _, b := range bodies {
				o.size += int64(len(b)) + botRow
			}
			if _, err := tx.Exec(ctx, `INSERT INTO bot_items (person, chat, id, body, device, change) SELECT $1, $2, x.id, x.body, $3, $4 + x.n FROM unnest($5::int[], $6::text[]) WITH ORDINALITY x (id, body, n)
				ON CONFLICT (person, chat, id) DO UPDATE SET body = excluded.body, device = excluded.device, change = excluded.change`, w.Person, id, w.Device, o.change, ids, bodies); err != nil {
				return err
			}
			o.change += int64(len(ids))
		}
		o.size += int64(len(in.Body) - len(before))
		out.Change = o.next()
		return one(tx.Exec(ctx, "UPDATE bot_chats SET body = $3, device = $4, busy = $5, heard = now(), change = $6 WHERE person = $1 AND id = $2", w.Person, id, string(in.Body), w.Device, in.Busy, out.Change))
	})
	return out, err
}

// TakeBotChat lets another computer go on with a chat.
func (s *Service) TakeBotChat(ctx context.Context, w Who, id string, in api.TakeBotChat) (out api.BotMark, err error) {
	err = s.changeBots(ctx, w, func(tx pgx.Tx, o *botOwner) error {
		var device string
		var busy bool
		var silent time.Duration
		if err := tx.QueryRow(ctx, "SELECT device, busy, now() - heard, change FROM bot_chats WHERE person = $1 AND id = $2 AND NOT gone", w.Person, id).Scan(&device, &busy, &silent, &out.Change); err != nil {
			return missing(err, errNotFound)
		}
		switch {
		case device == w.Device:
			return nil
		case busy && silent < api.BotSilence:
			return errBotBusy
		case busy && !in.Anyway:
			return errBotSilent
		}
		out.Change = o.next()
		return one(tx.Exec(ctx, "UPDATE bot_chats SET device = $3, busy = false, heard = now(), change = $4 WHERE person = $1 AND id = $2", w.Person, id, w.Device, out.Change))
	})
	return out, err
}

// BotItems returns what has changed in a chat since after. Without all, it leaves out what the device has sent itself.
func (s *Service) BotItems(ctx context.Context, w Who, id string, after int64, all bool) (out api.BotItems, err error) {
	out = api.BotItems{Last: after, Items: []api.BotItem{}}
	err = s.store.In(ctx, store.Scope{Person: w.Person}, func(tx pgx.Tx) error {
		if err := inOrganization(ctx, tx, w.Person); err != nil {
			return err
		}
		var there bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM bot_chats WHERE person = $1 AND id = $2 AND NOT gone)", w.Person, id).Scan(&there); err != nil {
			return err
		} else if !there {
			return errNotFound
		}
		rows, err := tx.Query(ctx, "SELECT id, body, change FROM bot_items WHERE person = $1 AND chat = $2 AND change > $3 AND ($4 OR device <> $5) ORDER BY change LIMIT $6", w.Person, id, after, all, w.Device, botRows)
		if err != nil {
			return err
		}
		defer rows.Close()
		size := 0
		for rows.Next() {
			var i api.BotItem
			var body string
			if err := rows.Scan(&i.ID, &body, &out.Last); err != nil {
				return err
			}
			i.Body = json.RawMessage(body)
			out.Items = append(out.Items, i)
			if size += len(body) + botRow; size > botAnswer {
				out.More = true
				return nil
			}
		}
		out.More = len(out.Items) == botRows
		return rows.Err()
	})
	return out, err
}

// ForgetBots removes the bots of people who have been in no organization for a while, until ctx ends.
func (s *Service) ForgetBots(ctx context.Context, failed func(error)) {
	t := time.NewTicker(forgetEvery)
	defer t.Stop()
	for {
		if err := s.forgetBots(ctx); err != nil && ctx.Err() == nil {
			failed(err)
		}
		select {
		case <-t.C:
		case <-ctx.Done():
			return
		}
	}
}

func (s *Service) forgetBots(ctx context.Context) error {
	return s.store.In(ctx, store.Scope{}, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "SELECT forget_bots()")
		return err
	})
}
