-- Put district ids synced since the up migration back where the previous
-- version of the service reads them. The metadata itself is left alone.
UPDATE students
SET district_id = student_metadata.metadata ->> 'districtId'
FROM student_metadata
WHERE student_metadata.id = students.id
  AND student_metadata.metadata ->> 'districtId' <> '';

ALTER TABLE student_metadata
    DROP CONSTRAINT student_metadata_is_object;
