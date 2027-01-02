package board

import (
	"context"
	"encoding/base64"
	"errors"

	"foxterm/internal/domain/board"
	"foxterm/internal/domain/org"
	"foxterm/internal/domain/picture"
	"foxterm/protocol/api"
)

var errImage = errors.New("This image was deleted.")

// Prepare makes an image ready, and keeps it on this computer until a text with it is saved. The text has it as
// ![name](image:ID).
func (s *Service) Prepare(account, organization string, data []byte) (id string, err error) {
	w, err := s.open(account, organization)
	if err != nil {
		return "", err
	}
	w.mu.Unlock()
	s.drawing.Lock()
	small, err := picture.Prepare(data)
	s.drawing.Unlock()
	if err != nil {
		return "", err
	}
	id = s.cfg.NewID()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.gone {
		return "", errGone
	}
	return id, s.cfg.Store.Wait(w.place, id, small)
}

// withImages sends the images that a text has and the server does not, and then the text.
func (s *Service) withImages(ctx context.Context, account, organization, on, text string, send func() error) error {
	p := board.Place{Account: account, Org: organization}
	var sent []string
	for _, id := range api.ImagesIn(text) {
		data, err := s.cfg.Store.Waiting(p, id)
		if err != nil {
			return err
		}
		if data == nil {
			continue
		}
		in := api.NewImage{ID: id, Name: board.ImageName(text, id), Data: data}
		if err := s.cfg.Call(ctx, account, "POST", org.Path(api.PathBoardImages, organization, on), in, nil); err != nil {
			return err
		}
		sent = append(sent, id)
	}
	if err := send(); err != nil {
		return err
	}
	w := s.of(p)
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, id := range sent {
		if !w.gone {
			_ = s.cfg.Store.Arrived(p, id) // otherwise it is sent once more, and the server has it already
		}
	}
	return nil
}

// bytes returns an image from this computer, or from the server. It never returns what somebody else has made without making
// it again.
func (s *Service) bytes(ctx context.Context, account, organization, id string) ([]byte, error) {
	if !api.BoardID(id) {
		return nil, errImage
	}
	w, err := s.open(account, organization)
	if err != nil {
		return nil, err
	}
	data, err := s.cfg.Store.Image(w.place, id)
	w.mu.Unlock()
	if data != nil || err != nil {
		return data, err
	}
	var got api.ImageData
	if err := s.cfg.Call(ctx, account, "GET", org.Path(api.PathImage, organization, id), nil, &got); err != nil {
		return nil, err
	}
	s.drawing.Lock()
	data, _, err = picture.Again(got.Data)
	s.drawing.Unlock()
	if err != nil {
		return nil, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.gone {
		return nil, errGone
	}
	_ = s.cfg.Store.WriteImage(w.place, id, data) // it is only faster the next time
	return data, nil
}

// Image returns an image as an address that the page can show.
func (s *Service) Image(ctx context.Context, account, organization, id string) (string, error) {
	data, err := s.bytes(ctx, account, organization, id)
	if err != nil {
		return "", err
	}
	kind := "image/jpeg"
	if len(data) > 1 && data[1] == 'P' {
		kind = "image/png"
	}
	return "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

// WipeImage removes an image for good, such as one that shows a password.
func (s *Service) WipeImage(ctx context.Context, account, organization, id string) error {
	err := s.change(ctx, account, organization, "DELETE", org.Path(api.PathImage, organization, id), nil, nil)
	if err == nil {
		err = s.cfg.Store.RemoveImage(board.Place{Account: account, Org: organization}, id)
	}
	return err
}
