package xmlsyntax

import "strings"

// Namespaces [12-15]: STag, ETag, EmptyElemTag and Attribute.
func (p *parser) startTag() error {
	if len(p.stack) >= MaxDepth {
		return ErrDepth
	}
	name, err := p.qname()
	if err != nil {
		return err
	}
	node := element{name: name, namespaces: make(map[string]string)}
	attrs := []string{}
	seen := map[string]bool{}
	empty := false
	for {
		hasSpace := p.skipSpace()
		if p.take("/>") {
			empty = true
			break
		}
		if p.take(">") {
			break
		}
		if !hasSpace {
			return ErrSyntax
		}
		name, err := p.qname()
		if err != nil || seen[name] {
			return ErrSyntax
		}
		seen[name] = true
		value, err := p.attributeValue()
		if err != nil {
			return err
		}
		prefix, local := splitName(name)
		if name == "xmlns" || prefix == "xmlns" {
			key := local
			if name == "xmlns" {
				key = ""
			}
			if key == "xmlns" || key != "" && value == "" ||
				key == "xml" && value != xmlURI || key != "xml" && value == xmlURI || value == xmlnsURI {
				return ErrSyntax
			}
			node.namespaces[key] = value
		} else {
			attrs = append(attrs, name)
		}
	}
	// Declarations apply to the entire start tag, regardless of their order.
	p.stack = append(p.stack, node)
	prefix, _ := splitName(node.name)
	if prefix == "xmlns" || prefix != "" && p.namespace(prefix) == "" {
		return ErrSyntax
	}
	type expandedName struct{ uri, local string }
	expanded := map[expandedName]bool{}
	for _, attr := range attrs {
		prefix, local := splitName(attr)
		uri := "" // Default namespaces never apply to unprefixed attributes.
		if prefix != "" {
			uri = p.namespace(prefix)
			if uri == "" {
				return ErrSyntax
			}
		}
		key := expandedName{uri, local}
		if expanded[key] {
			return ErrSyntax
		}
		expanded[key] = true
	}
	if empty {
		p.stack = p.stack[:len(p.stack)-1]
	}
	return nil
}

func (p *parser) endTag() error {
	name, err := p.qname()
	if err != nil || len(p.stack) == 0 || p.stack[len(p.stack)-1].name != name {
		return ErrSyntax
	}
	p.skipSpace()
	if !p.take(">") {
		return ErrSyntax
	}
	p.stack = p.stack[:len(p.stack)-1]
	return nil
}

func splitName(name string) (string, string) {
	prefix, local, found := strings.Cut(name, ":")
	if !found {
		return "", name
	}
	return prefix, local
}

func (p *parser) namespace(prefix string) string {
	if prefix == "xml" {
		return xmlURI
	}
	for i := len(p.stack) - 1; i >= 0; i-- {
		if uri, found := p.stack[i].namespaces[prefix]; found {
			return uri
		}
	}
	return ""
}
