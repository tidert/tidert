package server

const schedulePreviewRuns = 5

type schedulePreviewRequest struct {
	Schedule string `json:"schedule"`
	Timezone string `json:"timezone"`
	Count    int    `json:"count"`
}
