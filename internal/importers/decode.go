package importers

// DecodeDocument reads a JSON or YAML document with an object at the top
// level, as the importers do. YAML mappings with keys that are not strings
// (status codes, for one) may appear below it as map[any]any.
func DecodeDocument(data []byte) (map[string]any, error) {
	root, err := decode(data)
	return root, err
}
