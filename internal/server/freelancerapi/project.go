package freelancerapi

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

type ProjectPreflight struct {
	Status       string `json:"status"`
	CurrencyCode string `json:"currency_code"`
	Deleted      bool   `json:"deleted"`
}

var supportedBidCurrencies = map[string]bool{
	"USD": true,
	"EUR": true,
	"GBP": true,
	"AUD": true,
	"CAD": true,
	"NZD": true,
	"SGD": true,
	"HKD": true,
}

func (p ProjectPreflight) ValidateForBid() error {
	if p.Deleted {
		return fmt.Errorf("project deleted")
	}
	// The Freelancer REST API reports an open, biddable project as
	// status "active"; "open" is accepted for tolerance with fixture and
	// older payloads. Any other status means bidding is not possible.
	status := strings.ToUpper(strings.TrimSpace(p.Status))
	if status != "OPEN" && status != "ACTIVE" {
		return fmt.Errorf("project status %q is not open", p.Status)
	}
	if !supportedBidCurrencies[strings.ToUpper(strings.TrimSpace(p.CurrencyCode))] {
		return fmt.Errorf("unsupported bid currency %q", p.CurrencyCode)
	}
	return nil
}

func (c *Client) ProjectPreflight(ctx context.Context, projectID int64) (ProjectPreflight, error) {
	path := "/api/projects/0.1/projects/" + strconv.FormatInt(projectID, 10) + "/"
	var result struct {
		ID       int64  `json:"id"`
		Status   string `json:"status"`
		Deleted  bool   `json:"deleted"`
		Currency struct {
			Code string `json:"code"`
		} `json:"currency"`
	}
	if err := c.do(ctx, http.MethodGet, path, nil, &result); err != nil {
		return ProjectPreflight{}, err
	}
	if result.ID <= 0 || result.ID != projectID {
		return ProjectPreflight{}, fmt.Errorf("project preflight returned invalid id %d", result.ID)
	}
	if strings.TrimSpace(result.Status) == "" || strings.TrimSpace(result.Currency.Code) == "" {
		return ProjectPreflight{}, fmt.Errorf("project preflight missing status or currency")
	}
	return ProjectPreflight{
		Status:       result.Status,
		CurrencyCode: strings.ToUpper(strings.TrimSpace(result.Currency.Code)),
		Deleted:      result.Deleted,
	}, nil
}
