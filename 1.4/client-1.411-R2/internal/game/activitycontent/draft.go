package activitycontent

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
)

func (s *Store) Release(version string) (Release, error) { return s.loadMetadata(version) }

// Editing writes a new draft. Upload rejects any mutation of already-published
// identities/assets and carries their cumulative history forward.
func (s *Store) EditDraft(version string, c Catalog, actor string, known func(uint16) bool) (Release, error) {
	r, e := s.load(version)
	if e != nil {
		return Release{}, e
	}
	if len(c.Items) != len(r.Catalog.Items) {
		return Release{}, fmt.Errorf("编辑配置不能增删资源物品，请重新上传")
	}
	original := map[uint32]Item{}
	for _, x := range r.Catalog.Items {
		original[x.ID] = x
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	b, e := json.Marshal(c)
	if e != nil {
		return Release{}, e
	}
	w, _ := z.Create("catalog.json")
	w.Write(b)
	for _, x := range c.Items {
		old, ok := original[x.ID]
		if !ok || x.Category != old.Category {
			return Release{}, fmt.Errorf("不能更改资源对应的编号或类型")
		}
		for _, p := range ResourcePaths(x) {
			b, e := s.ReadFile(version, p)
			if e != nil {
				return Release{}, e
			}
			w, e := z.Create(p)
			if e != nil {
				return Release{}, e
			}
			if _, e = w.Write(b); e != nil {
				return Release{}, e
			}
		}
	}
	if e = z.Close(); e != nil {
		return Release{}, e
	}
	return s.Upload(buf.Bytes(), actor, known)
}
