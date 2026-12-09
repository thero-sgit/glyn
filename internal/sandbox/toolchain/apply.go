package toolchain

func Resolve(s Spec, root, cache string) Resolved {
	r := Resolved{
		Name: s.Name,
	}

	return r
}