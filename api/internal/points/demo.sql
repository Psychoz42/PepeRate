INSERT INTO points (id, world_id, x, z, kind, name, description, published_at) VALUES
    ('demo-mp1-fountain', 'mp1', -64, 80, 'public_space', 'Площадь у фонтана',
     'Небольшая площадь у развилки дорог. В середине — каменный фонтан, по краям — клумбы и скамейки под деревьями. Здесь удобно договориться о встрече перед прогулкой по МП1.', now()),
    ('demo-mp1-workshop', 'mp1', -175, 130, 'build', 'Мастерская на холме',
     'Деревянная мастерская на склоне. Под навесом устроена кузница, а с верхней террасы видна дорога к площади. Поднимайтесь по лестнице со стороны тропы.', now())
ON CONFLICT (id) DO NOTHING;

INSERT INTO point_authors (point_id, position, display_name) VALUES
    ('demo-mp1-workshop', 0, 'MossBrick'),
    ('demo-mp1-workshop', 1, 'NorthRafter'),
    ('demo-mp1-workshop', 2, 'SpruceSketch')
ON CONFLICT (point_id, position) DO NOTHING;

INSERT INTO point_photos (point_id, position, url, alt, caption) VALUES
    ('demo-mp1-fountain', 0, '/public/demo/fountain-v1.webp',
     'Каменный фонтан в центре площади с клумбами и деревьями',
     'Иллюстрация демоверсии')
ON CONFLICT (point_id, position) DO NOTHING;

INSERT INTO point_reviews (id, point_id, rating, author_label, body, published_at) VALUES
    ('demo-fountain-review-1', 'demo-mp1-fountain', 5, 'FernWalker',
     'Хорошее место для встречи. Фонтан видно с обеих дорог.', now() - interval '1 day'),
    ('demo-fountain-review-2', 'demo-mp1-fountain', 4, 'StoneKite',
     'Понравились клумбы вокруг площади. Вечером особенно красиво.', now() - interval '2 days'),
    ('demo-fountain-review-3', 'demo-mp1-fountain', 5, NULL, NULL, now() - interval '3 days')
ON CONFLICT (id) DO NOTHING;
