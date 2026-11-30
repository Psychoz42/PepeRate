package points

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Summary struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"name"`
	X    int    `json:"x"`
	Z    int    `json:"z"`
}

type Author struct {
	Name string `json:"name"`
}

type Photo struct {
	URL     string `json:"url"`
	Alt     string `json:"alt"`
	Caption string `json:"caption"`
}

type Rating struct {
	Average *float64 `json:"average"`
	Count   int      `json:"count"`
}

type Review struct {
	ID     string  `json:"id"`
	Rating int     `json:"rating"`
	Author *string `json:"author"`
	Text   *string `json:"text"`
}

type Detail struct {
	Summary
	WorldID     string   `json:"worldId"`
	Description string   `json:"description"`
	Authors     []Author `json:"authors"`
	Photos      []Photo  `json:"photos"`
	Rating      Rating   `json:"rating"`
	Reviews     []Review `json:"reviews"`
}

func List(ctx context.Context, db *pgxpool.Pool, worldID string) ([]Summary, error) {
	var list []Summary
	err := db.QueryRow(ctx, `
		SELECT COALESCE((
			SELECT jsonb_agg(jsonb_build_object(
				'id', p.id, 'kind', p.kind, 'name', p.name, 'x', p.x, 'z', p.z
			) ORDER BY p.name, p.id)
			FROM points p WHERE p.world_id = w.id AND p.published_at IS NOT NULL
		), '[]'::jsonb)
		FROM worlds w WHERE w.id = $1
	`, worldID).Scan(&list)
	return list, err
}

func Read(ctx context.Context, db *pgxpool.Pool, worldID, id string) (Detail, error) {
	var point Detail
	err := db.QueryRow(ctx, `
		SELECT p.id, p.kind, p.name, p.x, p.z, p.world_id, p.description,
			COALESCE((
				SELECT jsonb_agg(jsonb_build_object('name', a.display_name) ORDER BY a.position)
				FROM point_authors a WHERE a.point_id = p.id
			), '[]'::jsonb),
			COALESCE((
				SELECT jsonb_agg(jsonb_build_object(
					'url', f.url, 'alt', f.alt, 'caption', f.caption
				) ORDER BY f.position)
				FROM point_photos f WHERE f.point_id = p.id
			), '[]'::jsonb),
			r.average, r.total, r.reviews
		FROM points p
		CROSS JOIN LATERAL (
			SELECT avg(v.rating)::double precision AS average, count(*) AS total,
				COALESCE(jsonb_agg(jsonb_build_object(
					'id', v.id, 'rating', v.rating, 'author', v.author_label, 'text', v.body
				) ORDER BY v.published_at DESC, v.id), '[]'::jsonb) AS reviews
			FROM point_reviews v WHERE v.point_id = p.id AND v.published_at IS NOT NULL
		) r
		WHERE p.world_id = $1 AND p.id = $2 AND p.published_at IS NOT NULL
	`, worldID, id).Scan(
		&point.ID, &point.Kind, &point.Name, &point.X, &point.Z, &point.WorldID, &point.Description,
		&point.Authors, &point.Photos, &point.Rating.Average, &point.Rating.Count, &point.Reviews,
	)
	return point, err
}
