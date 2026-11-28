package probe

import "qqtang/internal/game/petcatalog"

func (s *Server) petCard(id uint16) (petcatalog.CardLink, bool) {
	if v, ok := s.petCardsByItem[id]; ok {
		return v, true
	}
	if s.activityContent != nil {
		return s.activityContent.PetCard(id)
	}
	return petcatalog.CardLink{}, false
}
func (s *Server) petCardID(id uint32) uint16 {
	if v := s.petCardItemByType[id]; v != 0 {
		return v
	}
	if s.activityContent != nil {
		if x, ok := s.activityContent.Pet(id); ok {
			return uint16(x.ID)
		}
	}
	return 0
}
func (s *Server) petInnate(id uint32) []byte {
	if v, ok := s.petInnateSkillsByType[id]; ok {
		return v
	}
	if s.activityContent != nil {
		if x, ok := s.activityContent.Pet(id); ok {
			return x.SkillBytes()
		}
	}
	return nil
}
