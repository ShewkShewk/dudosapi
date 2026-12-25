-- id is a students.id, deliberately without a foreign key: students are deleted
-- and re-inserted on every import, and their metadata must outlive that.
CREATE TABLE student_metadata
(
    id       INTEGER PRIMARY KEY,
    metadata JSONB NOT NULL DEFAULT '{}'
);
