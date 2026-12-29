package host

import (
	"crypto/rand"
	"errors"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/access"
)

// enrollTimeout is how long the owner has to add a device.
const enrollTimeout = 10 * time.Minute

// enrolment is the time in which one device can ask for approval.
type enrolment struct {
	until   time.Time
	timer   *time.Timer
	request *request
}

type request struct {
	id     string
	conn   *conn
	name   string
	answer chan error
}

// Enrolment is what the app window shows while the owner is adding a device.
type Enrolment struct {
	Until time.Time `json:"until"`
	// Request is set once a device asks.
	Request *EnrolRequest `json:"request"`
}

type EnrolRequest struct {
	// ID is for Approve and Refuse, so that they cannot apply to another device that asked meanwhile.
	ID string `json:"id"`
	// Name is what the device calls itself. It proves nothing.
	Name    string `json:"name"`
	Address string `json:"address"`
	// Code must be the same as on the screen of the device.
	Code string `json:"code"`
}

func (e *enrolment) state() *Enrolment {
	if e == nil {
		return nil
	}
	out := &Enrolment{Until: e.until}
	if r := e.request; r != nil {
		out.Request = &EnrolRequest{ID: r.id, Name: r.name, Address: r.conn.address, Code: r.conn.tls.Code}
	}
	return out
}

var (
	errEnrollClosed  = &api.Error{Code: api.EnrollClosed, Message: `The other computer is not adding a device. Choose "Add a device" there, in Settings > Remote access.`}
	errEnrollBusy    = &api.Error{Code: api.EnrollBusy, Message: "Another device is asking for approval at the moment."}
	errEnrollRefused = &api.Error{Code: api.EnrollRefused, Message: "This device was refused on the other computer."}
)

// OpenEnrolment lets one device ask for approval. Only the app window may call this.
func (s *Server) OpenEnrolment() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("Remote access is off.")
	}
	if s.enrolment == nil {
		e := &enrolment{until: time.Now().Add(enrollTimeout)}
		e.timer = time.AfterFunc(enrollTimeout, func() { s.endEnrolment(e, errEnrollClosed) })
		s.enrolment = e
	}
	s.mu.Unlock()
	s.cfg.OnChange()
	return nil
}

// CloseEnrolment stops adding a device.
func (s *Server) CloseEnrolment() {
	s.mu.Lock()
	e := s.enrolment
	s.mu.Unlock()
	s.endEnrolment(e, errEnrollClosed)
}

func (s *Server) endEnrolment(e *enrolment, err error) {
	s.mu.Lock()
	if e == nil || s.enrolment != e {
		s.mu.Unlock()
		return
	}
	s.enrolment = nil
	e.timer.Stop()
	if e.request != nil {
		e.request.answer <- err
	}
	s.mu.Unlock()
	s.cfg.OnChange()
}

var errRequestGone = errors.New("The device is no longer asking. Start again.")

// Approve adds the device that asks, under the name that the owner chose. Only the app window may
// call this, after the owner has compared the codes.
func (s *Server) Approve(requestID, name string) error {
	s.mu.Lock()
	e := s.enrolment
	if e == nil || e.request == nil || e.request.id != requestID {
		s.mu.Unlock()
		return errRequestGone
	}
	r := e.request
	d, err := s.cfg.Access.Add(r.conn.tls.Peer, name)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	event := r.conn.event("approve-device", "ok")
	event.Device = d.Name
	s.cfg.Access.Log.Add(event)
	s.endEnrolment(e, nil)
	return nil
}

// Refuse turns the device that asks away. Another one can still ask.
func (s *Server) Refuse(requestID string) error {
	s.mu.Lock()
	if s.enrolment == nil || s.enrolment.request == nil || s.enrolment.request.id != requestID {
		s.mu.Unlock()
		return errRequestGone
	}
	r := s.enrolment.request
	s.enrolment.request = nil
	r.answer <- errEnrollRefused
	s.mu.Unlock()
	s.cfg.Access.Log.Add(r.conn.event("approve-device", "refused"))
	s.cfg.OnChange()
	return nil
}

// enroll asks the owner to approve the device of a connection, and waits for the answer.
func (s *Server) enroll(c *conn, name string) error {
	if _, ok := s.cfg.Access.Device(c.device); ok {
		return nil
	}
	if c.relay != nil {
		return errEnrollClosed // only in the same network, also for a device that was in the list a moment ago
	}
	r := &request{id: rand.Text(), conn: c, name: access.CleanName(name), answer: make(chan error, 1)}
	s.mu.Lock()
	e := s.enrolment
	var err *api.Error
	switch {
	case e == nil:
		err = errEnrollClosed
	case e.request != nil:
		err = errEnrollBusy
	default:
		e.request = r
	}
	s.mu.Unlock()
	if err != nil {
		c.logRefused("enroll", err.Code)
		return err
	}
	s.cfg.Access.Log.Add(c.event("enroll", "waiting"))
	s.cfg.OnChange()

	select {
	case err := <-r.answer:
		return err
	case <-c.done:
		s.mu.Lock()
		if e.request == r {
			e.request = nil
		}
		s.mu.Unlock()
		s.cfg.OnChange()
		return errRequestGone
	}
}

func (s *Server) enrolling(c *conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.enrolment != nil && s.enrolment.request != nil && s.enrolment.request.conn == c
}
