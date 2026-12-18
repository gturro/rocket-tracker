package domain

type Rocket struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	RocketType string `json:"rocket_type"`
}
