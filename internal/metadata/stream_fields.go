package metadata

// StreamLabels resolves field names to VictoriaLogs labels when their automatic
// definitions agree across every selected index.
func StreamLabels(fieldsByIndex map[string]map[string]MappingField) map[string]string {
	var labels map[string]string
	for _, fields := range fieldsByIndex {
		if labels == nil {
			labels = make(map[string]string)
			for name, field := range fields {
				if label := streamLabel(name, field); label != "" {
					labels[name] = label
				}
			}
			continue
		}
		for name, label := range labels {
			if streamLabel(name, fields[name]) != label {
				delete(labels, name)
			}
		}
	}
	return labels
}

func streamLabel(name string, field MappingField) string {
	if field.Type != "keyword" || field.StreamField == "" {
		return ""
	}
	source := field.SourceField
	if source == "" {
		source = name
	}
	if source == field.StreamField {
		return source
	}
	return ""
}
