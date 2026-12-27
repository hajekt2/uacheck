package fontprog

type postTable struct {
	format  uint32
	indices []byte   // format 2: one name index per glyph
	names   [][]byte // format 2: the names past the Macintosh set
}

// GlyphName returns the name post gives to gid. Format 3 has no names and
// reports ErrAbsent.
func (f *SFNT) GlyphName(gid uint32) (string, error) {
	if err := f.requireGlyph(gid); err != nil {
		return "", err
	}
	post, err := f.post()
	if err != nil {
		return "", err
	}
	index := uint64(gid)
	switch post.format {
	case 0x00030000:
		return "", absent("post format 3 has no glyph names")
	case 0x00020000:
		if index >= uint64(len(post.indices)/2) {
			return "", absent("glyph %d has no post entry", gid)
		}
		index = uint64(be16(post.indices[2*gid:]))
		if index >= 32768 {
			return "", malformed("post name index %d is reserved", index)
		}
	}
	if index < uint64(len(macGlyphNames)) {
		return macGlyphNames[index], nil
	}
	if post.format == 0x00010000 {
		return "", absent("glyph %d is past the Macintosh set", gid)
	}
	index -= uint64(len(macGlyphNames))
	if index >= uint64(len(post.names)) {
		return "", malformed("post name for glyph %d is missing", gid)
	}
	return string(post.names[index]), nil
}

func (f *SFNT) readPost() (postTable, error) {
	table, err := f.table("post", 32)
	if err != nil {
		return postTable{}, err
	}
	post := postTable{format: be32(table)}
	switch post.format {
	case 0x00010000, 0x00030000:
		return post, nil
	case 0x00020000:
	default:
		return postTable{}, unsupported("post format %#08x", post.format)
	}
	if len(table) < 34 {
		return postTable{}, malformed("post format 2 truncated")
	}
	indices, ok := span(table, 34, 2*uint64(be16(table[32:])))
	if !ok {
		return postTable{}, malformed("post format 2 truncated")
	}
	post.indices = indices
	// Name indices stop below 32768, so later strings are unreachable.
	for rest := table[34+len(indices):]; len(rest) > 0 && len(post.names) < 32768-258; {
		n := int(rest[0])
		if n >= len(rest) {
			break // a cut name is reported when a glyph asks for it
		}
		post.names = append(post.names, rest[1:1+n])
		rest = rest[1+n:]
	}
	return post, nil
}
