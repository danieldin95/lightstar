package service

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/danieldin95/lightstar/pkg/schema"
)

// catalogNamePattern is shared by registered image and template names.
var catalogNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

// ValidCatalogName reports whether an image or template name is usable.
func ValidCatalogName(name string) bool {
	return catalogNamePattern.MatchString(name)
}

// Images is the image catalogue: registered datastore files plus metadata.
type Images struct {
	Lock  sync.RWMutex
	File  string
	Items map[string]*schema.Image `json:"images"`
	dirty bool
}

func (c *Images) Load(file string) error {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	c.File = file
	c.Items = make(map[string]*schema.Image)
	data, err := os.ReadFile(file)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := json.Unmarshal(data, &c.Items); err != nil {
		c.Items = make(map[string]*schema.Image)
		return err
	}
	if c.Items == nil {
		c.Items = make(map[string]*schema.Image)
	}
	// Before architecture was recorded, every template produced an x86 guest.
	for _, image := range c.Items {
		if image != nil && image.Arch == "" {
			image.Arch = schema.ArchX86
		}
	}
	return nil
}

func (c *Images) Save() error {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	if !c.dirty || c.File == "" {
		return nil
	}
	if err := savePrivateJSON(c.File, c.Items); err != nil {
		return err
	}
	c.dirty = false
	return nil
}

func (c *Images) Add(image schema.Image) error {
	if !ValidCatalogName(image.Name) {
		return fmt.Errorf("a valid image name is required")
	}
	arch, err := schema.NormalizeArch(image.Arch)
	if err != nil {
		return err
	}
	image.Arch = arch
	if image.Arch == "" {
		image.Arch = schema.ArchX86
	}
	c.Lock.Lock()
	defer c.Lock.Unlock()
	if c.Items == nil {
		c.Items = make(map[string]*schema.Image)
	}
	if _, ok := c.Items[image.Name]; ok {
		return fmt.Errorf("image %q already exists", image.Name)
	}
	copy := image
	c.Items[image.Name] = &copy
	c.dirty = true
	if err := savePrivateJSON(c.File, c.Items); err != nil {
		delete(c.Items, image.Name)
		return err
	}
	return nil
}

func (c *Images) Get(name string) (schema.Image, bool) {
	c.Lock.RLock()
	defer c.Lock.RUnlock()
	image := c.Items[name]
	if image == nil {
		return schema.Image{}, false
	}
	copy := *image
	copy.Owner = schema.NormalizeOwner(copy.Owner)
	return copy, true
}

// SetOwner updates the manager-visible owner metadata without changing the
// image identity or its datastore file.
func (c *Images) SetOwner(name, owner string) error {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	item, ok := c.Items[name]
	if !ok || item == nil {
		return os.ErrNotExist
	}
	old := item.Owner
	item.Owner = strings.TrimSpace(owner)
	if c.File == "" {
		return nil
	}
	if err := savePrivateJSON(c.File, c.Items); err != nil {
		item.Owner = old
		return err
	}
	return nil
}

func (c *Images) SetPublic(name string, public bool) error {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	item, ok := c.Items[name]
	if !ok || item == nil {
		return os.ErrNotExist
	}
	old := item.Public
	item.Public = public
	if c.File != "" {
		if err := savePrivateJSON(c.File, c.Items); err != nil {
			item.Public = old
			return err
		}
	}
	return nil
}

func (c *Images) List() []schema.Image {
	c.Lock.RLock()
	defer c.Lock.RUnlock()
	out := make([]schema.Image, 0, len(c.Items))
	for _, image := range c.Items {
		if image != nil {
			copy := *image
			copy.Owner = schema.NormalizeOwner(copy.Owner)
			out = append(out, copy)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (c *Images) Del(name string) (bool, error) {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	image, ok := c.Items[name]
	if !ok {
		return false, nil
	}
	delete(c.Items, name)
	if err := savePrivateJSON(c.File, c.Items); err != nil {
		c.Items[name] = image
		return false, err
	}
	return true, nil
}

// Templates is the template catalogue.
type Templates struct {
	Lock  sync.RWMutex
	File  string
	Items map[string]*schema.Template `json:"templates"`
	dirty bool
}

func (t *Templates) Load(file string) error {
	t.Lock.Lock()
	defer t.Lock.Unlock()
	t.File = file
	t.Items = make(map[string]*schema.Template)
	data, err := os.ReadFile(file)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := json.Unmarshal(data, &t.Items); err != nil {
		t.Items = make(map[string]*schema.Template)
		return err
	}
	if t.Items == nil {
		t.Items = make(map[string]*schema.Template)
	}
	return nil
}

func (t *Templates) Save() error {
	t.Lock.Lock()
	defer t.Lock.Unlock()
	if !t.dirty || t.File == "" {
		return nil
	}
	if err := savePrivateJSON(t.File, t.Items); err != nil {
		return err
	}
	t.dirty = false
	return nil
}

func (t *Templates) Add(template schema.Template) error {
	if !ValidCatalogName(template.Name) {
		return fmt.Errorf("a valid template name is required")
	}
	t.Lock.Lock()
	defer t.Lock.Unlock()
	if t.Items == nil {
		t.Items = make(map[string]*schema.Template)
	}
	if _, ok := t.Items[template.Name]; ok {
		return fmt.Errorf("template %q already exists", template.Name)
	}
	copy := template
	t.Items[template.Name] = &copy
	t.dirty = true
	if err := savePrivateJSON(t.File, t.Items); err != nil {
		delete(t.Items, template.Name)
		return err
	}
	return nil
}

func (t *Templates) Get(name string) (schema.Template, bool) {
	t.Lock.RLock()
	defer t.Lock.RUnlock()
	template := t.Items[name]
	if template == nil {
		return schema.Template{}, false
	}
	copy := *template
	copy.Owner = schema.NormalizeOwner(copy.Owner)
	return copy, true
}

// SetOwner updates the owner metadata of one template.
func (t *Templates) SetOwner(name, owner string) error {
	t.Lock.Lock()
	defer t.Lock.Unlock()
	item, ok := t.Items[name]
	if !ok || item == nil {
		return os.ErrNotExist
	}
	old := item.Owner
	item.Owner = strings.TrimSpace(owner)
	if t.File == "" {
		return nil
	}
	if err := savePrivateJSON(t.File, t.Items); err != nil {
		item.Owner = old
		return err
	}
	return nil
}

func (t *Templates) SetPublic(name string, public bool) error {
	t.Lock.Lock()
	defer t.Lock.Unlock()
	item, ok := t.Items[name]
	if !ok || item == nil {
		return os.ErrNotExist
	}
	old := item.Public
	item.Public = public
	if t.File != "" {
		if err := savePrivateJSON(t.File, t.Items); err != nil {
			item.Public = old
			return err
		}
	}
	return nil
}

func (t *Templates) List() []schema.Template {
	t.Lock.RLock()
	defer t.Lock.RUnlock()
	out := make([]schema.Template, 0, len(t.Items))
	for _, template := range t.Items {
		if template != nil {
			copy := *template
			copy.Owner = schema.NormalizeOwner(copy.Owner)
			out = append(out, copy)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (t *Templates) Del(name string) (bool, error) {
	t.Lock.Lock()
	defer t.Lock.Unlock()
	template, ok := t.Items[name]
	if !ok {
		return false, nil
	}
	delete(t.Items, name)
	if err := savePrivateJSON(t.File, t.Items); err != nil {
		t.Items[name] = template
		return false, err
	}
	return true, nil
}
