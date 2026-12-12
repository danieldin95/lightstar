package service

import (
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"time"
)

type Service struct {
	Zone         *Zone
	Users        *Users
	Permission   *Permission
	History      *History
	Session      *Session
	Tokens       *Tokens
	Meta         *InstanceMetas
	Images       *Images
	Templates    *Templates
	Secrets      *Secrets
	Environments *Environments
	Cluster      *Cluster
	Path         string
	Done         chan bool
	Ticker       *time.Ticker
}

var SERVICE = Service{
	Zone: &Zone{
		Host: make(map[string]*schema.Host, 32),
	},
	Users: &Users{
		Users: make(map[string]*schema.User, 32),
	},
	Permission: &Permission{
		Guest: RouteMatcher{
			Match: make([]Rule, 0, 32),
		},
	},
	History: &History{
		History: make([]*schema.History, 0, 128),
	},
	Session: &Session{
		Session: make(map[string]*schema.Session, 12),
	},
	Tokens: &Tokens{
		Tokens: make(map[string]*schema.Token, 16),
	},
	Meta: &InstanceMetas{
		Instances: make(map[string]*InstanceMeta, 32),
	},
	Images: &Images{
		Items: make(map[string]*schema.Image, 16),
	},
	Templates: &Templates{
		Items: make(map[string]*schema.Template, 16),
	},
	Secrets: &Secrets{
		Items: make(map[string]*secretRecord, 16),
	},
	Environments: &Environments{
		Items: make(map[string]*schema.Environment, 16),
	},
	Cluster: &Cluster{
		Nodes: make(map[string]*schema.ClusterNode, 8),
	},
	Done:   make(chan bool),
	Ticker: time.NewTicker(2 * time.Second),
}

func (s *Service) Load(path string) error {
	s.Path = path
	if err := s.Zone.Load(path + "/zone.json"); err != nil {
		libstar.Error("Service.Load.Zone %s", err)
	}
	if err := s.Users.Load(path + "/auth.json"); err != nil {
		return err
	}
	if err := s.Permission.Load(path + "/permission.json"); err != nil {
		libstar.Error("Service.Load.Permission %s", err)
	}
	if err := s.History.Load(path + "/history.json"); err != nil {
		libstar.Error("Service.Load.History %s", err)
	}
	if err := s.Session.Load(path + "/session.json"); err != nil {
		return err
	}
	// A missing tokens.json is fine: an installation may have no API tokens.
	if s.Tokens == nil {
		s.Tokens = &Tokens{}
	}
	if err := s.Tokens.Load(path + "/tokens.json"); err != nil {
		libstar.Error("Service.Load.Tokens %s", err)
	}
	if s.Meta == nil {
		s.Meta = &InstanceMetas{}
	}
	if err := s.Meta.Load(path + "/instances.json"); err != nil {
		libstar.Error("Service.Load.Meta %s", err)
	}
	if s.Images == nil {
		s.Images = &Images{}
	}
	if err := s.Images.Load(path + "/images.json"); err != nil {
		libstar.Error("Service.Load.Images %s", err)
	}
	if s.Templates == nil {
		s.Templates = &Templates{}
	}
	if err := s.Templates.Load(path + "/templates.json"); err != nil {
		libstar.Error("Service.Load.Templates %s", err)
	}
	if s.Secrets == nil {
		s.Secrets = &Secrets{}
	}
	if err := s.Secrets.Load(path+"/secrets.json", path+"/secret.key"); err != nil {
		libstar.Error("Service.Load.Secrets %s", err)
	}
	if s.Environments == nil {
		s.Environments = &Environments{}
	}
	if err := s.Environments.Load(path + "/environments.json"); err != nil {
		libstar.Error("Service.Load.Environments %s", err)
	}
	if s.Cluster == nil {
		s.Cluster = &Cluster{}
	}
	if err := s.Cluster.Load(path + "/cluster"); err != nil {
		libstar.Error("Service.Load.Cluster %s", err)
	}
	return nil
}

func (s *Service) Flush() {
	_ = s.Session.Save()
	_ = s.History.Save()
	if s.Tokens != nil {
		_ = s.Tokens.Save()
	}
	if s.Images != nil {
		_ = s.Images.Save()
	}
	if s.Templates != nil {
		_ = s.Templates.Save()
	}
	if s.Environments != nil {
		_ = s.Environments.Save()
	}
}

func (s *Service) Loop() {
	for {
		select {
		case <-s.Done:
			return
		case <-s.Ticker.C:
			s.Flush()
		}
	}
}
