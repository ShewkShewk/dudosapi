DROP TRIGGER IF EXISTS trigger_deletion_of_missing_schools ON students;

DROP TRIGGER IF EXISTS trigger_deletion_of_missing_schools ON school_entries;

DROP FUNCTION IF EXISTS delete_missing_schools();
