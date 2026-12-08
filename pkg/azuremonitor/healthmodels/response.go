package healthmodels

type healthModel struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Properties struct {
		DataPlaneURI string `json:"dataPlaneUri"`
	} `json:"properties"`
}

type entityDefinition struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Properties *struct {
		DisplayName string `json:"displayName"`
	} `json:"properties"`
	loadError error
}

func (e entityDefinition) displayName() string {
	if e.Properties == nil {
		return ""
	}
	return e.Properties.DisplayName
}

type relationshipDefinition struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Properties struct {
		ParentEntityName string `json:"parentEntityName"`
		ChildEntityName  string `json:"childEntityName"`
	} `json:"properties"`
}
