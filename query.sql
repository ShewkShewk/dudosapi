-- name: GetLoadedTournaments :many
SELECT id, updated_time
FROM tournaments;

-- name: GetTournament :one
SELECT id, date, name, updated_time
FROM tournaments
WHERE id = $1;

-- name: LoadTournament :exec
INSERT INTO tournaments (id, raw)
VALUES ($1, $2)
ON CONFLICT (id) DO UPDATE
    SET raw = EXCLUDED.raw;

-- name: DeleteTournament :exec
DELETE
FROM tournaments
WHERE id = $1;

-- name: InsertSchool :batchexec
INSERT INTO schools(id, name)
VALUES ($1, $2)
ON CONFLICT (id) DO UPDATE
    SET name = EXCLUDED.name;

-- name: InsertEvent :batchexec
INSERT INTO events(id, tournament_id, name)
VALUES ($1, $2, $3)
ON CONFLICT (id) DO UPDATE
    SET tournament_id = EXCLUDED.tournament_id,
        name          = EXCLUDED.name;

-- name: InsertEntry :batchexec
INSERT INTO entries(id, tournament_id, event_id, code, active)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT(id) DO UPDATE
    SET tournament_id = EXCLUDED.tournament_id,
        event_id      = EXCLUDED.event_id,
        code          = EXCLUDED.code,
        active        = EXCLUDED.active;

-- name: InsertStudent :batchexec
INSERT INTO students(id, school_id, first_name, middle_name, last_name, grad_year)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT(id) DO UPDATE
    SET school_id   = EXCLUDED.school_id,
        first_name  = EXCLUDED.first_name,
        middle_name = EXCLUDED.middle_name,
        last_name   = EXCLUDED.last_name,
        grad_year   = EXCLUDED.grad_year;

-- name: InsertStudentEntries :batchexec
INSERT INTO student_entries(student_id, entry_id)
VALUES ($1, $2)
ON CONFLICT(student_id, entry_id) DO NOTHING;

-- name: InsertRound :batchexec
INSERT INTO rounds(id, event_id, number, start_time, published)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT(id) DO UPDATE
    SET event_id   = EXCLUDED.event_id,
        number     = EXCLUDED.number,
        start_time = EXCLUDED.start_time,
        published  = EXCLUDED.published;

-- name: InsertSites :batchexec
INSERT INTO sites(id, name)
VALUES ($1, $2)
ON CONFLICT (id) DO UPDATE
    SET name = EXCLUDED.name;

-- name: InsertRooms :batchexec
INSERT INTO rooms(id, site_id, name)
VALUES ($1, $2, $3)
ON CONFLICT (id) DO UPDATE
    SET site_id = EXCLUDED.site_id,
        name    = EXCLUDED.name;

-- name: InsertSections :batchexec
INSERT INTO sections(id, round_id, room_id, flight)
VALUES ($1, $2, $3, $4)
ON CONFLICT (id) DO UPDATE
    SET round_id = EXCLUDED.round_id,
        room_id  = EXCLUDED.room_id,
        flight   = EXCLUDED.flight;

-- name: InsertBallots :batchexec
INSERT INTO ballots(id, section_id, judge_id, side, entry_id, started, result)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT(id) DO UPDATE
    SET section_id = EXCLUDED.section_id,
        judge_id   = EXCLUDED.judge_id,
        side       = EXCLUDED.side,
        entry_id   = EXCLUDED.entry_id,
        started    = EXCLUDED.started,
        result     = EXCLUDED.result;

-- name: InsertJudges :batchexec
INSERT INTO judges(id, tournament_id, person_id, first_name, last_name, email)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT(id) DO UPDATE
    SET tournament_id = EXCLUDED.tournament_id,
        person_id     = EXCLUDED.person_id,
        first_name    = EXCLUDED.first_name,
        last_name     = EXCLUDED.last_name,
        email         = EXCLUDED.email;

-- name: InsertSpeakerAwards :batchexec
INSERT INTO speaker_awards(tournament_id, event_id, rank, student_id)
VALUES ($1, $2, $3, $4)
ON CONFLICT (tournament_id, event_id, rank) DO UPDATE
    SET student_id = EXCLUDED.student_id;

-- name: GetLatestPublishedRoundsPerEvent :many
SELECT DISTINCT ON (events.name) rounds.event_id   AS event_id,
                                 events.name       AS event_name,
                                 rounds.number     AS round_number,
                                 rounds.id         AS round_id,
                                 rounds.start_time AS start_time
FROM rounds
         JOIN events
              ON events.id = rounds.event_id
WHERE events.tournament_id = $1
  AND published = TRUE
ORDER BY events.name, rounds.number DESC;

-- name: InsertEntryAwards :batchexec
INSERT INTO entry_awards(tournament_id, event_id, rank, entry_id)
VALUES ($1, $2, $3, $4)
ON CONFLICT (tournament_id, event_id, rank) DO UPDATE
    SET event_id = EXCLUDED.event_id;

-- name: GetPairingsWithBallots :many
WITH unique_section_judges AS (SELECT DISTINCT ON (ballots.section_id, judges.id) ballots.section_id,
                                                                                  judges.id,
                                                                                  judges.first_name,
                                                                                  judges.last_name,
                                                                                  judges.person_id,
                                                                                  ballots.started
                               FROM ballots
                                        LEFT JOIN judges ON ballots.judge_id = judges.id
                                        JOIN sections ON ballots.section_id = sections.id
                               WHERE sections.round_id = ANY ($1::int[])
                                 AND judges.id IS NOT NULL),
     judges_aggregated AS (SELECT section_id,
                                  JSON_AGG(
                                          JSON_BUILD_OBJECT('id', id, 'firstName', first_name, 'lastName', last_name,
                                                            'personId', person_id, 'started', started)
                                  ) AS aggregated_judges
                           FROM unique_section_judges
                           GROUP BY section_id),
     matchups_with_ballots AS (SELECT section_id,
                                      MAX(sections.flight)                                         AS flight,
                                      MAX(rounds.event_id)                                         AS event_id,
                                      MAX(room_id)                                                 AS room_id,
                                      MAX(entry_id) FILTER (WHERE side = 'AFF')                    AS aff_team,
                                      MAX(entry_id) FILTER (WHERE side = 'NEG')                    AS neg_team,
                                      JSON_AGG(
                                      JSON_BUILD_OBJECT('side', side, 'result', result, 'judge', ballots.judge_id)
                                              ) FILTER (WHERE result IS NOT NULL AND side = 'AFF') AS aff_ballots,
                                      JSON_AGG(
                                      JSON_BUILD_OBJECT('side', side, 'result', result, 'judge', ballots.judge_id)
                                              ) FILTER (WHERE result IS NOT NULL AND side = 'NEG') AS neg_ballots
                               FROM ballots
                                        JOIN sections ON ballots.section_id = sections.id
                                        JOIN rounds ON sections.round_id = rounds.id
                               WHERE sections.round_id = ANY ($1::int[])
                               GROUP BY section_id)
SELECT matchups_with_ballots.event_id::int AS event_id,
       matchups_with_ballots.section_id    AS section_id,
       matchups_with_ballots.flight::int   AS flight,
       rooms.id                            AS room_id,
       rooms.name                          AS room_name,
       aff_entries.id                      AS aff_team_entry_id,
       aff_entries.code                    AS aff_team_entry_code,
       neg_entries.id                      AS neg_team_entry_id,
       neg_entries.code                    As neg_team_entry_code,
       matchups_with_ballots.aff_ballots   AS aff_team_ballots,
       matchups_with_ballots.neg_ballots   AS neg_team_ballots,
       judges_aggregated.aggregated_judges AS associated_judges
FROM matchups_with_ballots
         LEFT JOIN entries AS aff_entries ON aff_team = aff_entries.id
         LEFT JOIN entries AS neg_entries ON neg_team = neg_entries.id
         LEFT JOIN rooms ON room_id = rooms.id
         LEFT JOIN judges_aggregated ON matchups_with_ballots.section_id = judges_aggregated.section_id
ORDER BY flight, room_name;

-- name: GetTournamentCount :one
SELECT COUNT(id) as tournament_count
FROM tournaments;

-- name: GetCompletedRoundCount :one
SELECT COUNT(DISTINCT ballots.section_id)
FROM ballots
WHERE started = TRUE;

-- name: InsertSchoolEntries :batchexec
INSERT INTO school_entries(tournament_id, school_id, on_site)
VALUES ($1, $2, $3)
ON CONFLICT (tournament_id, school_id) DO UPDATE
    SET tournament_id = EXCLUDED.tournament_id,
        school_id     = EXCLUDED.school_id,
        on_site       = EXCLUDED.on_site;

-- name: GetSchoolStatus :many
SELECT s.id       AS school_id,
       s.name     AS school_name,
       se.on_site AS checked_in
FROM school_entries se
         JOIN public.schools s on se.school_id = s.id
WHERE se.tournament_id = $1
ORDER BY school_name;

-- name: GetEventSchoolCounts :many
-- One row per (event, school) over ACTIVE entries only. An entry with students
-- from several schools counts once for each of those schools, while the event
-- totals count distinct entries, so they can be less than the sum of the
-- per-school counts.
WITH active_entry_students AS (SELECT en.id        AS entry_id,
                                      en.event_id  AS event_id,
                                      st.id        AS student_id,
                                      st.school_id AS school_id
                               FROM entries en
                                        JOIN student_entries sen ON sen.entry_id = en.id
                                        JOIN students st ON st.id = sen.student_id
                               WHERE en.tournament_id = $1
                                 AND en.active IS TRUE),
     event_totals AS (SELECT event_id,
                             COUNT(DISTINCT entry_id)   AS entry_count,
                             COUNT(DISTINCT student_id) AS student_count
                      FROM active_entry_students
                      GROUP BY event_id)
SELECT ev.id                          AS event_id,
       ev.name                        AS event_name,
       et.entry_count                 AS event_entry_count,
       et.student_count               AS event_student_count,
       sc.id                          AS school_id,
       sc.name                        AS school_name,
       COUNT(DISTINCT aes.entry_id)   AS school_entry_count,
       COUNT(DISTINCT aes.student_id) AS school_student_count
FROM active_entry_students aes
         JOIN events ev ON ev.id = aes.event_id
         JOIN event_totals et ON et.event_id = aes.event_id
         JOIN schools sc ON sc.id = aes.school_id
GROUP BY ev.id, ev.name, et.entry_count, et.student_count, sc.id, sc.name
ORDER BY ev.name, ev.id, sc.name, sc.id;

-- name: GetSchools :many
WITH school_tournament_count AS (SELECT school_entries.school_id,
                                        COUNT(*) AS count
                                 FROM school_entries
                                 WHERE school_entries.on_site IS TRUE
                                 GROUP BY school_entries.school_id),
     school_student_count AS (SELECT school_id AS id, COUNT(*) AS count FROM students GROUP BY school_id)
SELECT schools.id                                 AS school_id,
       schools.name                               AS school_name,
       COALESCE(school_tournament_count.count, 0) AS tournament_count,
       COALESCE(school_student_count.count, 0)    AS student_count
FROM schools
         LEFT JOIN school_tournament_count
                   ON schools.id = school_tournament_count.school_id
         LEFT JOIN school_student_count
                   ON schools.id = school_student_count.id
ORDER BY school_name;

-- name: GetSchool :one
SELECT *
FROM schools
WHERE id = $1;

-- name: GetSchoolStudents :many
-- Every stored student of the school, whether or not they have an active entry.
-- metadata is NULL when there is none. tournament_count only counts tournaments
-- where the student has an active entry.
SELECT students.id,
       students.first_name,
       students.middle_name,
       students.last_name,
       students.grad_year,
       student_metadata.metadata,
       (SELECT COUNT(DISTINCT entries.tournament_id)
        FROM student_entries
                 JOIN entries ON student_entries.entry_id = entries.id
        WHERE student_entries.student_id = students.id
          AND entries.active) AS tournament_count
FROM students
         LEFT JOIN student_metadata ON student_metadata.id = students.id
WHERE students.school_id = $1
ORDER BY students.last_name, students.first_name, students.id;

-- name: GetStudent :one
-- metadata is NULL when there is none. tournaments has one element per
-- tournament the student has an entry in, and is [] when there are none.
SELECT students.id,
       students.first_name,
       students.middle_name,
       students.last_name,
       students.grad_year,
       schools.id   AS school_id,
       schools.name AS school_name,
       student_metadata.metadata,
       (SELECT COALESCE(JSON_AGG(JSON_BUILD_OBJECT('tournamentId', tournaments.id,
                                                   'tournamentName', tournaments.name,
                                                   'active', st.active)
                                 ORDER BY tournaments.date, tournaments.id), '[]')
        FROM (SELECT entries.tournament_id,
                     BOOL_OR(entries.active) AS active -- active if any of their entries there is active
              FROM student_entries
                       JOIN entries ON student_entries.entry_id = entries.id
              WHERE student_entries.student_id = students.id
              GROUP BY entries.tournament_id) st
                 JOIN tournaments ON tournaments.id = st.tournament_id)::json AS tournaments
FROM students
         JOIN schools ON schools.id = students.school_id
         LEFT JOIN student_metadata ON student_metadata.id = students.id
WHERE students.id = $1;

-- name: GetEvents :many
SELECT id,
       name                                                                            AS event_name,
       (SELECT COUNT(*) FROM speaker_awards WHERE speaker_awards.event_id = events.id) AS speaker_awards_count,
       (SELECT COUNT(*) FROM entry_awards WHERE entry_awards.event_id = events.id)     AS entry_awards_count
FROM events
WHERE events.tournament_id = $1;

-- name: GetSpeakerAwards :many
SELECT speaker_awards.rank                                     as rank,
       CONCAT_WS(' ', students.first_name, students.last_name) AS student_name,
       schools.name                                            AS school_name
FROM speaker_awards
         JOIN students ON speaker_awards.student_id = students.id
         JOIN schools ON students.school_id = schools.id
WHERE tournament_id = $1
  AND event_id = $2
ORDER BY rank
LIMIT $3;

-- name: GetEntryAwards :many
SELECT ea.rank,
       e.code                                             AS entry_code,
       string_agg(DISTINCT s.name, ' / ' ORDER BY s.name) AS school_names
FROM entry_awards ea
         JOIN entries e ON e.id = ea.entry_id
         LEFT JOIN student_entries se ON se.entry_id = ea.entry_id
         LEFT JOIN students st ON st.id = se.student_id
         LEFT JOIN schools s ON s.id = st.school_id
WHERE ea.tournament_id = @tournament_id
  AND ea.event_id = @event_id
GROUP BY ea.rank, e.code
ORDER BY ea.rank
LIMIT @row_limit;

-- name: GetTournamentSchoolResults :many
WITH school_event_entries AS (
    -- one row per (school, event, entry), however many of the school's students are on it
    SELECT DISTINCT students.school_id, entries.event_id, entries.id AS entry_id
    FROM student_entries
             JOIN entries ON student_entries.entry_id = entries.id
             JOIN students ON student_entries.student_id = students.id
    WHERE entries.tournament_id = @tournament_id
      AND entries.active),
     entry_rounds AS (
         -- one row per entry per round (section), with that entry's ballot split
         SELECT see.school_id,
                see.event_id,
                COUNT(*) FILTER (WHERE ballots.result IN ('WIN', 'BYE'))  AS ballots_won,
                COUNT(*) FILTER (WHERE ballots.result IN ('LOSS', 'FFT')) AS ballots_lost
         FROM school_event_entries see
                  JOIN ballots ON ballots.entry_id = see.entry_id
         GROUP BY see.school_id, see.event_id, see.entry_id, ballots.section_id),
     school_records AS (SELECT school_id,
                               event_id,
                               COUNT(*) FILTER (WHERE ballots_won > ballots_lost) AS wins,
                               COUNT(*) FILTER (WHERE ballots_lost > ballots_won) AS losses
                        FROM entry_rounds
                        GROUP BY school_id, event_id),
     school_counts AS (SELECT students.school_id                         AS school_id,
                              schools.name                               AS school_name,
                              entries.event_id                           AS event_id,
                              events.name                                AS event_name,
                              COUNT(DISTINCT student_entries.entry_id)   AS entry_count,
                              COUNT(DISTINCT student_entries.student_id) AS student_count
                       FROM student_entries
                                JOIN entries ON student_entries.entry_id = entries.id
                                JOIN students ON student_entries.student_id = students.id
                                JOIN schools ON students.school_id = schools.id
                                JOIN events ON entries.event_id = events.id
                       WHERE entries.tournament_id = @tournament_id
                         AND entries.active
                       GROUP BY students.school_id, schools.name, entries.event_id, events.name)
SELECT sc.*,
       COALESCE(sr.wins, 0)   AS wins,
       COALESCE(sr.losses, 0) AS losses
FROM school_counts sc
         LEFT JOIN school_records sr
                   ON sr.school_id = sc.school_id AND sr.event_id = sc.event_id;

-- name: GetStudentParticipationReport :many
-- district_id is the empty string when unset.
WITH student_tournaments AS (SELECT student_entries.student_id,
                                    entries.tournament_id,
                                    BOOL_OR(entries.active) AS active -- active if any of their entries there is active
                             FROM student_entries
                                      JOIN entries ON student_entries.entry_id = entries.id
                             GROUP BY student_entries.student_id, entries.tournament_id)
SELECT students.id                                         AS student_id,
       students.first_name                                 AS student_first_name,
       students.last_name                                  AS student_last_name,
       COALESCE(student_metadata.metadata ->> 'districtId', '')::text AS district_id,
       schools.name                                        AS school_name,
       COUNT(*)                                            AS tournament_count,
       JSON_AGG(JSON_BUILD_OBJECT('tournamentId', tournaments.id,
                                  'tournamentName', tournaments.name,
                                  'active', st.active)
                ORDER BY tournaments.date, tournaments.id) AS tournament_participation
FROM student_tournaments st
         JOIN students ON st.student_id = students.id
         JOIN tournaments ON st.tournament_id = tournaments.id
         JOIN schools ON students.school_id = schools.id
         LEFT JOIN student_metadata ON student_metadata.id = students.id
GROUP BY students.id, students.first_name, students.last_name, student_metadata.id, schools.name
ORDER BY schools.name, students.last_name, students.first_name, students.id;

-- name: InsertDistrictIdForStudent :batchexec
-- Sets only the districtId key, keeping the rest of the student's metadata.
INSERT INTO student_metadata(id, metadata)
VALUES (sqlc.arg(id), jsonb_build_object('districtId', sqlc.arg(district_id)::text))
ON CONFLICT (id) DO UPDATE
    SET metadata = student_metadata.metadata || EXCLUDED.metadata;

-- name: GetStudentsForDistrictIdSync :many
-- Every stored student, narrowed to those with at least one entry (active or
-- not) in tournament_id and to those of school_id, for each that is not NULL.
-- Unless force is true, only those whose district id is still unset.
SELECT students.id, students.school_id
FROM students
         LEFT JOIN student_metadata ON student_metadata.id = students.id
WHERE (sqlc.narg(tournament_id)::int IS NULL
    OR EXISTS (SELECT 1
               FROM student_entries
                        JOIN entries ON entries.id = student_entries.entry_id
               WHERE student_entries.student_id = students.id
                 AND entries.tournament_id = sqlc.narg(tournament_id)::int))
  AND (sqlc.narg(school_id)::int IS NULL OR students.school_id = sqlc.narg(school_id)::int)
  AND (sqlc.arg(force)::boolean OR COALESCE(student_metadata.metadata ->> 'districtId', '') = '')
ORDER BY students.school_id, students.id;

-- name: GetTournamentActiveStudents :many
-- Every student on at least one active entry in the tournament, once each.
-- district_id is the empty string when unset.
SELECT DISTINCT students.id,
                students.first_name,
                students.middle_name,
                students.last_name,
                COALESCE(student_metadata.metadata ->> 'districtId', '')::text AS district_id,
                schools.name AS school_name
FROM students
         JOIN student_entries ON student_entries.student_id = students.id
         JOIN entries ON entries.id = student_entries.entry_id
         JOIN schools ON schools.id = students.school_id
         LEFT JOIN student_metadata ON student_metadata.id = students.id
WHERE entries.tournament_id = $1
  AND entries.active
ORDER BY schools.name, students.last_name, students.first_name, students.id;

-- name: SearchStudents :many
-- Every token must appear, ignoring case, in one of the student's names. tokens
-- are ILIKE patterns: the caller escapes their wildcards. school_id only filters
-- when it is not NULL. Students whose last name starts with a token come first.
-- district_id is the empty string when unset.
SELECT students.id,
       students.first_name,
       students.middle_name,
       students.last_name,
       students.grad_year,
       schools.id   AS school_id,
       schools.name AS school_name,
       COALESCE(student_metadata.metadata ->> 'districtId', '')::text AS district_id
FROM students
         JOIN schools ON schools.id = students.school_id
         LEFT JOIN student_metadata ON student_metadata.id = students.id
WHERE (sqlc.narg(school_id)::int IS NULL OR students.school_id = sqlc.narg(school_id)::int)
  AND NOT EXISTS (SELECT 1
                  FROM unnest(sqlc.arg(tokens)::text[]) AS token
                  WHERE concat_ws(' ', students.first_name, students.middle_name, students.last_name)
                            NOT ILIKE '%' || token || '%')
ORDER BY EXISTS (SELECT 1
                 FROM unnest(sqlc.arg(tokens)::text[]) AS token
                 WHERE students.last_name ILIKE token || '%') DESC,
         students.last_name, students.first_name, students.id
LIMIT sqlc.arg(max_results)::int;

-- name: GetStudentMetadata :one
SELECT metadata
FROM student_metadata
WHERE id = $1;

-- name: PatchStudentMetadata :one
-- Sets the keys in changes, then removes removed_keys (which must not be NULL),
-- leaving the student's other keys alone. Returns no row, and stores nothing,
-- for a student who neither exists nor already has metadata.
INSERT INTO student_metadata(id, metadata)
SELECT sqlc.arg(id)::int, sqlc.arg(changes)::jsonb
WHERE EXISTS (SELECT 1 FROM students WHERE students.id = sqlc.arg(id)::int)
   OR EXISTS (SELECT 1 FROM student_metadata existing WHERE existing.id = sqlc.arg(id)::int)
ON CONFLICT (id) DO UPDATE
    SET metadata = (student_metadata.metadata || EXCLUDED.metadata) - sqlc.arg(removed_keys)::text[]
RETURNING metadata;

-- name: GetSectionJudges :many
-- One row per judge; a stored section without judges has one row with a null
-- judge, and an unknown section has no rows.
SELECT DISTINCT events.tournament_id,
                rounds.id AS round_id,
                judges.id AS judge_id,
                judges.person_id
FROM sections
         JOIN rounds ON sections.round_id = rounds.id
         JOIN events ON rounds.event_id = events.id
         LEFT JOIN ballots ON ballots.section_id = sections.id
         LEFT JOIN judges ON ballots.judge_id = judges.id
WHERE sections.id = $1
ORDER BY judge_id;
