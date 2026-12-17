package service

import (
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"time"
)

type Service struct {
	Users           *Users
	Permission      *Permission
	History         *History
	Session         *Session
	Tokens          *Tokens
	Meta            *InstanceMetas
	Images          *Images
	Templates       *Templates
	Secrets         *Secrets
	CatalogAuths    *CatalogAuths
	Environments    *Environments
	Cluster         *Cluster
	ClusterEnvs     *ClusterEnvironments
	ClusterNetworks *ClusterNetworks
	ClusterOwners   *ClusterOwners
	Path            string
	Done            chan bool
	Ticker          *time.Ticker
}

var SERVICE = Service{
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
	CatalogAuths: &CatalogAuths{},
	Environments: &Environments{
		Items: make(map[string]*schema.Environment, 16),
	},
	Cluster: &Cluster{
		Nodes: make(map[string]*schema.ClusterNode, 8),
	},
	ClusterEnvs: &ClusterEnvironments{
		Items: make(map[string]*schema.ClusterEnvironmentRecord, 8),
	},
	ClusterNetworks: &ClusterNetworks{
		Items: make(map[string]*schema.ClusterNetworkRecord, 8),
	},
	ClusterOwners: &ClusterOwners{
		Items: make(map[string]ClusterOwnerRecord, 8),
	},
	Done:   make(chan bool),
	Ticker: time.NewTicker(2 * time.Second),
}

// authReloadInterval is how often the credential file is checked for changes.
// Polling one stat is cheap and works the same on every platform without a
// file-watcher dependency. It is a variable so tests can shorten it.
var authReloadInterval = 2 * time.Second

func (s *Service) Load(path string) error {
	s.Path = path
	if err := s.Users.Load(path + "/auth.json"); err != nil {
		return err
	}
	s.watchAuthFile(path + "/auth.json")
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
	if s.CatalogAuths == nil {
		s.CatalogAuths = &CatalogAuths{}
	}
	if err := s.CatalogAuths.Load(path+"/catalog.json", path+"/catalog.key"); err != nil {
		libstar.Error("Service.Load.CatalogAuths %s", err)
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
	if s.ClusterEnvs == nil {
		s.ClusterEnvs = &ClusterEnvironments{}
	}
	if err := s.ClusterEnvs.Load(path + "/cluster/environments.json"); err != nil {
		libstar.Error("Service.Load.ClusterEnvs %s", err)
	}
	if s.ClusterNetworks == nil {
		s.ClusterNetworks = &ClusterNetworks{}
	}
	if err := s.ClusterNetworks.Load(path + "/cluster/networks.json"); err != nil {
		libstar.Error("Service.Load.ClusterNetworks %s", err)
	}
	if s.ClusterOwners == nil {
		s.ClusterOwners = &ClusterOwners{}
	}
	if err := s.ClusterOwners.Load(path + "/cluster/owners.json"); err != nil {
		libstar.Error("Service.Load.ClusterOwners %s", err)
	}
	return nil
}

// watchAuthFile hot-reloads auth.json for the life of the process: an offline
// password reset, a copied user file or a manual edit takes effect within one
// interval without restarting the daemon. A broken or missing file keeps the
// previous credentials serving requests.
func (s *Service) watchAuthFile(file string) {
	go func() {
		ticker := time.NewTicker(authReloadInterval)
		defer ticker.Stop()
		for {
			select {
			case <-s.Done:
				return
			case <-ticker.C:
				reloaded, err := s.Users.ReloadIfChanged()
				if err != nil {
					libstar.Warn("Service.authReload %s: %v", file, err)
					continue
				}
				if reloaded {
					libstar.Info("Service.authReload %s: credentials reloaded", file)
				}
			}
		}
	}()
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
	if s.ClusterEnvs != nil {
		_ = s.ClusterEnvs.Save()
	}
	if s.ClusterNetworks != nil {
		_ = s.ClusterNetworks.Save()
	}
	if s.ClusterOwners != nil {
		_ = s.ClusterOwners.Save()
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
