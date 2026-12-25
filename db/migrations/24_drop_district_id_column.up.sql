-- Copy again, to catch ids the previous version of the service wrote between
-- migration 23 and its replacement being deployed.
INSERT INTO student_metadata(id, metadata)
SELECT id, jsonb_build_object('districtId', district_id)
FROM students
WHERE district_id IS NOT NULL
ON CONFLICT (id) DO UPDATE
    -- The right-hand side wins, so anything already in metadata is kept.
    SET metadata = EXCLUDED.metadata || student_metadata.metadata;

ALTER TABLE students
    DROP COLUMN district_id;
