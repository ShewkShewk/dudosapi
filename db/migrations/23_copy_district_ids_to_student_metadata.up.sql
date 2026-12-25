-- District ids are merged into metadata with ||, which only merges keys when
-- both sides are objects.
ALTER TABLE student_metadata
    ADD CONSTRAINT student_metadata_is_object CHECK (jsonb_typeof(metadata) = 'object');

-- students.district_id is kept for now: the previous version of the service
-- still uses it until this one is deployed.
INSERT INTO student_metadata(id, metadata)
SELECT id, jsonb_build_object('districtId', district_id)
FROM students
WHERE district_id IS NOT NULL
ON CONFLICT (id) DO UPDATE
    -- The right-hand side wins, so anything already in metadata is kept.
    SET metadata = EXCLUDED.metadata || student_metadata.metadata;
