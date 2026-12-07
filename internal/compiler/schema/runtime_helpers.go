package schema

func (a *AppDefinition) RuntimeHooksOrNil() []Hook {
	if a == nil || a.Runtime == nil {
		return nil
	}
	return a.Runtime.Hooks
}
