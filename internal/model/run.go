package model

import "github.com/gomnium/gomnium/orm"

// Run survives server restarts. Policy contains the resolved configuration for this run.
type Run struct {
	orm.Model
	ID                 int
	TicketKey          string `orm:"unique"`
	ProjectID          int
	IssueID            int
	Title              string
	Status             string
	Position           int
	Rounds             int
	Policy             string
	Detail             string
	Feedback           string
	Review             *string
	VerifiedTarget     *string
	MergeRequest       int
	MergeRequestURL    string `orm:"default:"`
	RepairTrigger      string `orm:"default:"`
	Family             int
	Children           string
	NoteCursor         int64
	Usage              string
	Base               string
	Head               string
	ChildClosePending  bool `orm:"default:false"`
	ChildCloseComplete bool `orm:"default:false"`
}
