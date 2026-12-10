package ambito

import "context"

type clave struct{}
type Acceso struct {
	Empresa int
	Super   bool
	Nombre  string
}

func Con(ctx context.Context, a Acceso) context.Context { return context.WithValue(ctx, clave{}, a) }
func De(ctx context.Context) Acceso                     { a, _ := ctx.Value(clave{}).(Acceso); return a }
