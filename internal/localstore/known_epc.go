package localstore

// IsKnownEPC reports whether the synced map has epc as a tool tag (active or
// not) or as a user badge. A tools sync cannot make a known EPC "more known",
// so only unknown EPCs are worth a sync.
func (s *LocalStore) IsKnownEPC(epc string) (bool, error) {
	if epc == "" {
		return false, nil
	}
	var known bool
	err := s.db.QueryRow(`
		SELECT EXISTS (SELECT 1 FROM tool_tags WHERE uii = ?)
		    OR EXISTS (SELECT 1 FROM users WHERE rfid_tag = ?)
	`, epc, epc).Scan(&known)
	return known, err
}
