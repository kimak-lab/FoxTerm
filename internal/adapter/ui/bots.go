package ui

import (
	"time"

	"foxterm/internal/domain/bot"
	"foxterm/internal/usecase/bots"
)

// chatWait is how long the page gets no more of a chat after each time. What a bot writes comes in many small parts.
const chatWait = 50 * time.Millisecond

// BotService is the chats with the bots of the user. It is only for the window: a bot works with all rights of the user, and
// only they answer what it asks for, so nothing that agents or other computers reach may call it.
type BotService struct{ bots *bots.Service }

// Overview returns the bots with their chats. The page gets it again with each "bots" event.
func (s *BotService) Overview() bot.Overview { return s.bots.Overview() }

// Create makes a bot and returns its ID, Edit changes one, and Delete deletes it with its chats.
func (s *BotService) Create(p bot.Profile) (string, error) { return s.bots.Create(p) }
func (s *BotService) Edit(id string, p bot.Profile) error  { return s.bots.Edit(id, p) }
func (s *BotService) Delete(id string) error               { return s.bots.Delete(id) }
func (s *BotService) DeleteChat(id string) error           { return s.bots.DeleteChat(id) }

// Trust lets all bots work in the folder of a project.
func (s *BotService) Trust(projectID string) error { return s.bots.Trust(projectID) }

// Open returns what was said in a chat. The page gets what changes in it with each "bot-chat" event, until it opens another
// one, or none with an empty ID.
func (s *BotService) Open(chat string) (bot.Page, error) { return s.bots.Open(chat) }

// Send sends a message, and returns the ID of its chat. Retry sends the last one again after a failure.
func (s *BotService) Send(m bot.Message) (string, error) { return s.bots.Send(m) }
func (s *BotService) Retry(chat string) error            { return s.bots.Retry(chat) }

// Sync says which server has the bots for the other computers of the user, or with "" that none has.
func (s *BotService) Sync(account string) error { return s.bots.Choose(account) }

// Compare says what the user should know before they go on with a chat of another computer here, in this project or in none.
func (s *BotService) Compare(chat, project string) (bots.Comparison, error) {
	return s.bots.Compare(chat, project)
}

// Continue lets a chat go on at this computer. anyway is for the user who was told that the other one does not answer.
func (s *BotService) Continue(chat, project string, anyway bool) (bots.Continued, error) {
	return s.bots.Continue(chat, project, anyway)
}

// Stop ends what the bot does now.
func (s *BotService) Stop(chat string) error { return s.bots.Stop(chat) }

// Answer allows or denies what a bot asks for, this one time.
func (s *BotService) Answer(chat string, item int, allow bool) error {
	return s.bots.Answer(chat, item, allow)
}

// Output returns what a tool has returned.
func (s *BotService) Output(chat string, item int) (string, error) { return s.bots.Output(chat, item) }

// BotsChanged is told when a bot or one of its chats is different, and BotSays when there is more in the open chat.
func (a *App) BotsChanged() {
	wake(a.botsChanged)
	wake(a.looked) // for the notifications, and the title of the window
}
func (a *App) BotSays() { wake(a.botSays) }

func (a *App) followChat() {
	for range a.botSays {
		if u, ok := a.parts.Bots.Update(); ok {
			a.app.Event.Emit("bot-chat", u)
		}
		time.Sleep(chatWait)
	}
}
