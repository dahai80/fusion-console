package server

import (
	"fmt"
	"log"
	"net/http"
	"sort"
	"time"
)

type dashboardProjectCard struct {
	ProjectID       string   `json:"project_id"`
	Code            string   `json:"code"`
	Title           string   `json:"title"`
	Status          string   `json:"status"`
	State           string   `json:"state"`
	StageID         string   `json:"stage_id"`
	StageName       string   `json:"stage_name"`
	Worker          string   `json:"worker"`
	CompletedStages int      `json:"completed_stages"`
	TotalStages     int      `json:"total_stages"`
	TokensIn        int64    `json:"tokens_in"`
	TokensOut       int64    `json:"tokens_out"`
	ModelCost       float64  `json:"model_cost"`
	CostRecorded    bool     `json:"cost_recorded"`
	QuotePrice      *string  `json:"quote_price"`
	CreatedAt       string   `json:"created_at"`
	Warnings        []string `json:"warnings,omitempty"`
}

type dashboardFinance struct {
	OrderCount         int      `json:"order_count"`
	QuotedProjectCount int      `json:"quoted_project_count"`
	ProjectCount       int      `json:"project_count"`
	OrderAmount        *float64 `json:"order_amount"`
	ModelCost          *float64 `json:"model_cost"`
	CostProjectCount   int      `json:"cost_project_count"`
	Revenue            *float64 `json:"revenue"`
	OtherCosts         *float64 `json:"other_costs"`
	Profit             *float64 `json:"profit"`
	ProfitMargin       *float64 `json:"profit_margin"`
	Status             string   `json:"status"`
	Currency           string   `json:"currency"`
}

type dashboardProjectsResponse struct {
	Source    string                 `json:"source"`
	FetchedAt string                 `json:"fetched_at"`
	Projects  []dashboardProjectCard `json:"projects"`
	Finance   dashboardFinance       `json:"finance"`
	Warnings  []string               `json:"warnings,omitempty"`
}

func (s *Server) handleDashboardProjects(w http.ResponseWriter, r *http.Request) {
	if !s.domainFactoryEnabled() {
		writeJSON(w, http.StatusOK, map[string]string{"source": "offline"})
		return
	}
	read := func() (dashboardProjectsResponse, error) {
		cfgRaw, err := s.domainFactory.configGet()
		if err != nil {
			return dashboardProjectsResponse{}, err
		}
		readiness, err := s.domainFactory.readinessStatus()
		if err != nil {
			return dashboardProjectsResponse{}, err
		}
		leads, err := s.domainFactory.leadList()
		if err != nil {
			return dashboardProjectsResponse{}, err
		}
		projects, err := s.domainFactory.projectList()
		if err != nil {
			return dashboardProjectsResponse{}, err
		}
		events, err := s.domainFactory.auditQuery("project", "", 0, 1000)
		if err != nil {
			return dashboardProjectsResponse{}, err
		}
		approvals, err := s.domainFactory.approvalList()
		if err != nil {
			return dashboardProjectsResponse{}, err
		}
		runs, err := s.domainFactory.runList("")
		if err != nil {
			return dashboardProjectsResponse{}, err
		}
		deliveries, err := s.domainFactory.outboundList("")
		if err != nil {
			return dashboardProjectsResponse{}, err
		}
		eventsByProject := map[string][]auditEvent{}
		for _, event := range events.Events {
			eventsByProject[event.EntityID] = append(eventsByProject[event.EntityID], event)
		}
		bp := parseBPConfig(cfgRaw)
		cfg := buildPipelineConfig(bp, readiness, leads, projects, eventsByProject, approvals, deliveries.Deliveries, runs.Runs)
		projectByID := make(map[string]projectRow, len(projects))
		for _, project := range projects {
			projectByID[project.ID] = project
		}
		currency := bpStr(bpMap(cfgRaw["Rates"]), "Currency")
		if currency == "" {
			currency = "CNY"
		}
		response := dashboardProjectsResponse{
			Source: "api", FetchedAt: time.Now().UTC().Format(time.RFC3339),
			Projects: make([]dashboardProjectCard, 0),
			Finance:  dashboardFinance{Status: "complete", Currency: currency},
		}
		for _, task := range cfg.Tasks {
			project := projectByID[task.ProjectID]
			if project.Status != "active" {
				continue
			}
			card := dashboardProjectCard{
				ProjectID: project.ID, Code: project.Code, Title: task.Title,
				Status: project.Status, State: task.State, StageID: task.StageID,
				StageName: pipelineStageName(task.StageID), Worker: task.Worker,
				TotalStages: len(cfg.Stages), CreatedAt: project.CreatedAt,
			}
			stageKnown := false
			for _, stage := range cfg.Stages {
				if stage.ID == task.StageID {
					stageKnown = true
					break
				}
				card.CompletedStages++
			}
			if !stageKnown {
				card.CompletedStages = 0
				warning := fmt.Sprintf("Project %s has an unknown stage; progress is unavailable", project.Code)
				card.Warnings = append(card.Warnings, warning)
				response.Warnings = append(response.Warnings, warning)
				response.Finance.Status = "partial"
			}
			response.Projects = append(response.Projects, card)
		}
		response.Finance.ProjectCount = len(response.Projects)
		response.Finance.Status = "partial"
		response.Warnings = append(response.Warnings, "Open-project approved quotes and order counts are unavailable until domain-factory#19 provides the read contract")
		costs, err := s.domainFactory.costsReport()
		if err != nil {
			log.Printf("server: dashboard project costs unavailable: %v", err)
			response.Warnings = append(response.Warnings, "Project model costs are unavailable")
		} else {
			var total float64
			for i := range response.Projects {
				cost := costs[response.Projects[i].ProjectID]
				response.Projects[i].TokensIn = cost.TokensIn
				response.Projects[i].TokensOut = cost.TokensOut
				response.Projects[i].ModelCost = cost.ModelCost
				response.Projects[i].CostRecorded = cost.Recorded
				if cost.Recorded {
					response.Finance.CostProjectCount++
					total += cost.ModelCost
				}
			}
			response.Finance.ModelCost = &total
		}
		sort.Strings(response.Warnings)
		return response, nil
	}
	response, err := read()
	if err != nil {
		log.Printf("server: dashboard project read unavailable, serving offline state: %v", err)
		writeJSON(w, http.StatusOK, map[string]string{"source": "offline"})
		return
	}
	writeJSON(w, http.StatusOK, response)
}
