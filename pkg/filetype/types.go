package filetype

type Type struct {
	MIME string
	Ext  string
}

var allowed = map[string]Type{
	"image/jpeg": {MIME: "image/jpeg", Ext: ".jpg"},
	"image/png":  {MIME: "image/png", Ext: ".png"},
}

func Allowed(mime string) (Type, bool) {
	t, ok := allowed[mime]
	return t, ok
}
