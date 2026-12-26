package dtos

type OrderResponse struct {
	ID     int64  `json:"id"`
	Status string `json:"status"`
	Total  int64  `json:"total"`
}

type EvalRiderActor struct {
	ID       int64  `json:"id"`
	Token    string `json:"token"`
	Capacity int    `json:"capacity"`
}

type EvalRestaurantActor struct {
	ID    string `json:"id"`
	Token string `json:"token"`
}

type EvalCustomerActor struct {
	ID    int64  `json:"id"`
	Token string `json:"token"`
}

type EvalActorsResponse struct {
	Riders      []EvalRiderActor      `json:"riders"`
	Restaurants []EvalRestaurantActor `json:"restaurants"`
	Customers   []EvalCustomerActor   `json:"customers"`
}
