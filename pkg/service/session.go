package service

import (
	"encoding/json"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"os"
	"sync"
	"time"
)

type Session struct {
	Lock    sync.RWMutex
	File    string
	Session map[string]*schema.Session `json:"session"`
}

func (s *Session) Save() error {
	s.Lock.Lock()
	defer s.Lock.Unlock()
	s.pruneLocked()
	return savePrivateJSON(s.File, s.Session)
}

func (s *Session) pruneLocked() {
	for key, obj := range s.Session {
		if obj == nil {
			delete(s.Session, key)
			continue
		}
		expires, err := time.Parse(time.RFC3339, obj.Expires)
		if obj.Value != "" || obj.User == "" || obj.AuthVersion == "" || err != nil || !time.Now().Before(expires) {
			delete(s.Session, key)
		}
	}
}

func (s *Session) Load(file string) error {
	s.Lock.Lock()
	defer s.Lock.Unlock()
	s.File = file
	s.Session = make(map[string]*schema.Session)
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &s.Session); err != nil {
		s.Session = make(map[string]*schema.Session)
		return err
	}
	if s.Session == nil {
		s.Session = make(map[string]*schema.Session)
	}
	s.pruneLocked()
	return savePrivateJSON(file, s.Session)
}

func (s *Session) Add(obj *schema.Session) {
	s.Lock.Lock()
	defer s.Lock.Unlock()
	copy := *obj
	s.Session[obj.Uuid] = &copy
}

func (s *Session) Mod(obj *schema.Session) {
	s.Lock.Lock()
	defer s.Lock.Unlock()
	if _, ok := s.Session[obj.Uuid]; ok {
		copy := *obj
		s.Session[obj.Uuid] = &copy
	}
}

func (s *Session) Del(key string) {
	s.Lock.Lock()
	defer s.Lock.Unlock()
	if _, ok := s.Session[key]; ok {
		delete(s.Session, key)
	}
}

func (s *Session) Get(key string) *schema.Session {
	s.Lock.RLock()
	defer s.Lock.RUnlock()
	obj := s.Session[key]
	if obj == nil {
		return nil
	}
	copy := *obj
	return &copy
}

func (s *Session) AddAndSave(obj *schema.Session) {
	s.Add(obj)
	if err := s.Save(); err != nil {
		libstar.Warn("Session.AddAndSave %s", err)
	}
}

func (s *Session) List(user string) <-chan *schema.Session {
	c := make(chan *schema.Session, 128)
	go func() {
		s.Lock.RLock()
		defer s.Lock.RUnlock()

		for _, h := range s.Session {
			c <- h
		}
		c <- nil //Finish channel by nil.
	}()
	return c
}
