package domain

type Launch struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	MissionName *string `json:"mission_name"`
	Status      string  `json:"status"`
	Location    *string `json:"location"`
	Net         *string `json:"net"`
	WindowStart *string `json:"window_start"`
	WindowEnd   *string `json:"window_end"`
	CreatedAt   string  `json:"created_at"`
	UpdatedAt   string  `json:"updated_at"`

	Rocket *Rocket `json:"rocket"`
	// RocketType is only populated when the full type definition is requested.
	RocketType *RocketType `json:"rocket_type,omitempty"`
}
