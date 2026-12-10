package models

import (
	"GESTOCK_MID/ambito"
	"context"
	"database/sql"
	"time"

	"github.com/beego/beego/v2/client/orm"
)

type CategoriaPostgres struct {
	EmpresaID         *int      `json:"empresa_id"`
	ID                int       `json:"id_categoria"`
	Nombre            string    `json:"nombre"`
	Activo            bool      `json:"activo"`
	FechaCreacion     time.Time `json:"fecha_creacion"`
	FechaModificacion time.Time `json:"fecha_modificacion"`
}

func ListarCategorias(ctx context.Context) ([]CategoriaPostgres, error) {
	db, err := orm.GetDB("default")
	if err != nil {
		return nil, err
	}

	filas, err := db.QueryContext(ctx, `
        SELECT id, nombre, activo, fecha_creacion, fecha_modificacion, id_empresa
        FROM inventario.categoria WHERE ($1 OR id_empresa=$2)
        ORDER BY nombre, id
    `, ambito.De(ctx).Super, ambito.De(ctx).Empresa)
	if err != nil {
		return nil, err
	}
	defer filas.Close()

	categorias := make([]CategoriaPostgres, 0)
	for filas.Next() {
		var categoria CategoriaPostgres
		if err := filas.Scan(
			&categoria.ID, &categoria.Nombre, &categoria.Activo,
			&categoria.FechaCreacion, &categoria.FechaModificacion, &categoria.EmpresaID,
		); err != nil {
			return nil, err
		}
		categorias = append(categorias, categoria)
	}
	return categorias, filas.Err()
}

func categoriaTx(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	_, e = tx.ExecContext(ctx, "SELECT set_config('gestock.usuario',$1,true)", ambito.De(ctx).Nombre)
	if e != nil {
		tx.Rollback()
		return nil, e
	}
	return tx, nil
}

func CrearCategoria(ctx context.Context, nombre string, empresa int) (CategoriaPostgres, error) {
	var categoria CategoriaPostgres
	db, err := orm.GetDB("default")
	if err != nil {
		return categoria, err
	}

	tx, err := categoriaTx(ctx, db)
	if err != nil {
		return categoria, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `
INSERT INTO inventario.categoria (nombre,id_empresa)
VALUES ($1,NULLIF($2,0))
RETURNING id, nombre, activo, fecha_creacion, fecha_modificacion, id_empresa
`, nombre, empresa).Scan(
		&categoria.ID, &categoria.Nombre, &categoria.Activo,
		&categoria.FechaCreacion, &categoria.FechaModificacion, &categoria.EmpresaID,
	)
	if err == nil {
		err = tx.Commit()
	}
	return categoria, err
}

func BuscarCategoriaPorID(ctx context.Context, id int64) (CategoriaPostgres, error) {
	var categoria CategoriaPostgres
	db, err := orm.GetDB("default")
	if err != nil {
		return categoria, err
	}

	err = db.QueryRowContext(ctx, `
SELECT id, nombre, activo, fecha_creacion, fecha_modificacion, id_empresa
FROM inventario.categoria
WHERE id = $1 AND ($2 OR id_empresa=$3)
`, id, ambito.De(ctx).Super, ambito.De(ctx).Empresa).Scan(
		&categoria.ID, &categoria.Nombre, &categoria.Activo,
		&categoria.FechaCreacion, &categoria.FechaModificacion, &categoria.EmpresaID,
	)
	return categoria, err
}

func ActualizarCategoria(ctx context.Context, id int64, nombre string) (CategoriaPostgres, error) {
	var categoria CategoriaPostgres
	db, err := orm.GetDB("default")
	if err != nil {
		return categoria, err
	}

	tx, err := categoriaTx(ctx, db)
	if err != nil {
		return categoria, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `
UPDATE inventario.categoria
SET nombre = $1
WHERE id = $2 AND ($3 OR id_empresa=$4)
RETURNING id, nombre, activo, fecha_creacion, fecha_modificacion, id_empresa
`, nombre, id, ambito.De(ctx).Super, ambito.De(ctx).Empresa).Scan(
		&categoria.ID, &categoria.Nombre, &categoria.Activo,
		&categoria.FechaCreacion, &categoria.FechaModificacion, &categoria.EmpresaID,
	)
	if err == nil {
		err = tx.Commit()
	}
	return categoria, err
}

func DesactivarCategoria(ctx context.Context, id int64) error {
	db, err := orm.GetDB("default")
	if err != nil {
		return err
	}

	var idDesactivado int64
	tx, err := categoriaTx(ctx, db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `
UPDATE inventario.categoria
SET activo = false
WHERE id = $1 AND activo AND ($2 OR id_empresa=$3)
RETURNING id
`, id, ambito.De(ctx).Super, ambito.De(ctx).Empresa).Scan(&idDesactivado)
	if err == nil {
		err = tx.Commit()
	}
	return err
}
