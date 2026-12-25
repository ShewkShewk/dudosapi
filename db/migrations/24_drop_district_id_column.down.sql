ALTER TABLE students
    ADD COLUMN district_id TEXT;

UPDATE students
SET district_id = student_metadata.metadata ->> 'districtId'
FROM student_metadata
WHERE student_metadata.id = students.id
  AND student_metadata.metadata ->> 'districtId' <> '';
