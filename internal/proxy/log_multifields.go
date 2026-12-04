package proxy

import "example.com/kibana-victorialogs-adapter/internal/metadata"

func keywordSubfields(fieldsByIndex map[string]map[string]metadata.MappingField) map[string]string {
	var aliases map[string]string
	for _, definitions := range fieldsByIndex {
		if aliases == nil {
			aliases = make(map[string]string)
			for name, field := range definitions {
				if field.Type == "keyword" && field.SourceField != "" {
					aliases[name] = field.SourceField
				}
			}
			continue
		}
		for name, source := range aliases {
			field := definitions[name]
			if field.Type != "keyword" || field.SourceField != source {
				delete(aliases, name)
			}
		}
	}
	return aliases
}
