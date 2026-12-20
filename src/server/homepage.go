package server

import (
	"net/http"

	"github.com/apimgr/gitignore/src/common/i18n"
)

type homepageBadge struct {
	Label  string `json:"label"`
	Status string `json:"status"`
}

type homepageAction struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	URL     string `json:"url"`
	Primary bool   `json:"primary"`
}

type homepageStat struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Value string `json:"value"`
}

type homepageItem struct {
	ID          string  `json:"id"`
	Label       string  `json:"label"`
	URL         *string `json:"url"`
	Description string  `json:"description"`
}

type homepageCommand struct {
	ID      string `json:"id"`
	Lang    string `json:"lang"`
	Command string `json:"command"`
}

type homepageSection struct {
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Items       []homepageItem    `json:"items,omitempty"`
	Commands    []homepageCommand `json:"commands,omitempty"`
	Component   string            `json:"component,omitempty"`
}

type homepageData struct {
	Title         string            `json:"title"`
	Description   string            `json:"description"`
	Badge         *homepageBadge    `json:"badge"`
	LeadComponent *string           `json:"lead_component"`
	Actions       []homepageAction  `json:"actions"`
	Stats         []homepageStat    `json:"stats"`
	Sections      []homepageSection `json:"sections"`
}

func (s *Server) homepage(r *http.Request) homepageData {
	return homepageData{
		Title:       i18n.TF(r, "homepage.title", "project_name", "gitignore"),
		Description: i18n.TF(r, "homepage.description", "project_name", "gitignore"),
		Actions:     []homepageAction{},
		Stats:       []homepageStat{},
		Sections:    []homepageSection{},
	}
}

func (s *Server) handleAPIHomepage(w http.ResponseWriter, r *http.Request) {
	sendAPIResponseOK(w, s.homepage(r))
}
