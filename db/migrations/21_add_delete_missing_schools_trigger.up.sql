-- Deletes the schools of the rows just removed once nothing references them.
-- Students must be checked as well as school_entries: students.school_id
-- cascades, so deleting a school that still has students would delete them too,
-- even if they are entered in another tournament.
CREATE OR REPLACE FUNCTION delete_missing_schools()
    RETURNS TRIGGER AS
$$
BEGIN
    DELETE
    FROM schools
    WHERE schools.id IN (SELECT school_id FROM old_rows)
      AND NOT EXISTS (SELECT 1 FROM school_entries WHERE school_entries.school_id = schools.id)
      AND NOT EXISTS (SELECT 1 FROM students WHERE students.school_id = schools.id);
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

-- Deleting a tournament empties both tables, in no guaranteed order, so each
-- needs a trigger: whichever is emptied last removes the school.
CREATE TRIGGER trigger_deletion_of_missing_schools
    AFTER DELETE
    ON school_entries
    REFERENCING OLD TABLE AS old_rows
    FOR EACH STATEMENT
EXECUTE FUNCTION delete_missing_schools();

CREATE TRIGGER trigger_deletion_of_missing_schools
    AFTER DELETE
    ON students
    REFERENCING OLD TABLE AS old_rows
    FOR EACH STATEMENT
EXECUTE FUNCTION delete_missing_schools();

-- One-time cleanup of schools orphaned before these triggers existed.
DELETE
FROM schools
WHERE NOT EXISTS (SELECT 1 FROM school_entries WHERE school_entries.school_id = schools.id)
  AND NOT EXISTS (SELECT 1 FROM students WHERE students.school_id = schools.id);
