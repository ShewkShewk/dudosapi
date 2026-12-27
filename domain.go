package main

import "encoding/json"

type Tournament struct {
	Id          int    `json:"id"`
	Date        string `json:"date"`
	Name        string `json:"name"`
	Loaded      bool   `json:"loaded"`
	UpdatedTime string `json:"updatedTime"`
}

type BallotResult string

const (
	WIN     BallotResult = "WIN"
	LOSS    BallotResult = "LOSS"
	BYE     BallotResult = "BYE"
	FFT     BallotResult = "FFT"
	UNKNOWN BallotResult = "UNKNOWN"
)

type Entry struct {
	Id   int    `json:"id"`
	Name string `json:"name"`
}

type Judge struct {
	Id       int    `json:"id"`
	PersonId int    `json:"personId"`
	Name     string `json:"name"`
	Started  bool   `json:"started"`
}

type Pairing struct {
	SectionId int           `json:"sectionId"`
	Flight    int           `json:"flight"`
	Room      *string       `json:"room"`
	AffEntry  *Entry        `json:"affEntry"`
	AffResult *BallotResult `json:"affResult"`
	NegEntry  *Entry        `json:"negEntry"`
	NegResult *BallotResult `json:"negResult"`
	Judges    []Judge       `json:"judges"`
}

type EventPairing struct {
	Name      string    `json:"name"`
	Number    int       `json:"number"`
	Flighted  bool      `json:"flighted"`
	StartTime string    `json:"startTime"`
	Pairings  []Pairing `json:"pairings"`
}

type TournamentPairings struct {
	Name          string         `json:"name"`
	UpdateTime    string         `json:"updateTime"`
	EventPairings []EventPairing `json:"eventPairings"`
}

type Summary struct {
	TournamentCount int64 `json:"tournamentCount"`
	RoundCount      int64 `json:"roundCount"`
}

type SchoolStatus struct {
	Id        int32  `json:"id"`
	Name      string `json:"schoolName"`
	CheckedIn bool   `json:"checkedIn"`
}

type TournamentSchoolsStatus struct {
	Name          string         `json:"name"`
	UpdateTime    string         `json:"updateTime"`
	SchoolsStatus []SchoolStatus `json:"schoolsStatus"`
}

type SchoolEntryCount struct {
	Id           int32  `json:"id"`
	Name         string `json:"name"`
	EntryCount   int64  `json:"entryCount"`
	StudentCount int64  `json:"studentCount"`
}

type EventSchoolCounts struct {
	Id           int32              `json:"id"`
	Name         string             `json:"name"`
	EntryCount   int64              `json:"entryCount"`
	StudentCount int64              `json:"studentCount"`
	Schools      []SchoolEntryCount `json:"schools"`
}

type TournamentEventSchoolCounts struct {
	Name   string              `json:"name"`
	Events []EventSchoolCounts `json:"events"`
}

type School struct {
	Id              int32  `json:"id"`
	Name            string `json:"name"`
	TournamentCount int    `json:"tournamentCount"`
	StudentCount    int    `json:"studentCount"`
}

type SchoolStudent struct {
	TabroomId  int32  `json:"tabroomId"`
	FirstName  string `json:"firstName"`
	MiddleName string `json:"middleName"`
	LastName   string `json:"lastName"`
	GradYear   int32  `json:"gradYear"`
	// TournamentCount only counts tournaments where the student has an active
	// entry.
	TournamentCount int `json:"tournamentCount"`
	// Metadata is the whole metadata document, district id included, or null if
	// none is stored.
	Metadata json.RawMessage `json:"metadata"`
}

type Student struct {
	TabroomId  int32  `json:"tabroomId"`
	FirstName  string `json:"firstName"`
	MiddleName string `json:"middleName"`
	LastName   string `json:"lastName"`
	GradYear   int32  `json:"gradYear"`
	SchoolId   int32  `json:"schoolId"`
	SchoolName string `json:"schoolName"`
	// Metadata is the whole metadata document, district id included, or null if
	// none is stored.
	Metadata    json.RawMessage                `json:"metadata"`
	Tournaments []TournamentParticipationEntry `json:"tournaments"`
}

type StudentSearchResult struct {
	TabroomId int32 `json:"tabroomId"`
	// DistrictId is nil until a district id sync has filled it in.
	DistrictId *string `json:"districtId"`
	FirstName  string  `json:"firstName"`
	MiddleName string  `json:"middleName"`
	LastName   string  `json:"lastName"`
	GradYear   int32   `json:"gradYear"`
	SchoolId   int32   `json:"schoolId"`
	SchoolName string  `json:"schoolName"`
}

type Event struct {
	Id                 int32  `json:"id"`
	Name               string `json:"name"`
	SpeakerAwardsCount int    `json:"speakerAwardsCount"`
	EntryAwardsCount   int    `json:"entryAwardsCount"`
}

type SpeakerAward struct {
	Rank        int32  `json:"rank"`
	StudentName string `json:"studentName"`
	SchoolName  string `json:"schoolName"`
}

type EntryAward struct {
	Rank       int32  `json:"rank"`
	EntryName  string `json:"entryName"`
	SchoolName string `json:"schoolName"`
}

type TournamentSchoolResult struct {
	SchoolId   int32                         `json:"schoolId"`
	SchoolName string                        `json:"schoolName"`
	Events     []TournamentSchoolEventResult `json:"events"`
}

type TournamentSchoolEventResult struct {
	Id           int32  `json:"id"`
	Name         string `json:"name"`
	EntryCount   int32  `json:"entryCount"`
	StudentCount int32  `json:"studentCount"`
	EntryWins    int32  `json:"entryWins"`
	EntryLosses  int32  `json:"entryLosses"`
}

type StudentParticipationReport struct {
	StudentId               int32                          `json:"studentId"`
	StudentFirstName        string                         `json:"studentFirstName"`
	StudentLastName         string                         `json:"studentLastName"`
	DistrictId              *string                        `json:"districtId"`
	SchoolName              string                         `json:"schoolName"`
	TournamentCount         int                            `json:"tournamentCount"`
	TournamentParticipation []TournamentParticipationEntry `json:"tournaments"`
}

type TournamentParticipationEntry struct {
	TournamentId   int32  `json:"tournamentId"`
	TournamentName string `json:"tournamentName"`
	Active         bool   `json:"active"`
}

type TournamentActiveStudent struct {
	TabroomId int32 `json:"tabroomId"`
	// DistrictId is nil until a district id sync has filled it in.
	DistrictId *string `json:"districtId"`
	FirstName  string  `json:"firstName"`
	MiddleName string  `json:"middleName"`
	LastName   string  `json:"lastName"`
	SchoolName string  `json:"schoolName"`
}
