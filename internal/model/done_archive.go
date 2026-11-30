package model

type DoneArchiveItem struct {
	ID        string     `json:"id"`
	Version   int64      `json:"version"`
	Title     string     `json:"title"`
	DoneAt    TimeString `json:"done_at,omitempty"`
	TicketURL string     `json:"ticket_url,omitempty"`
	PRID      string     `json:"pr_id,omitempty"`
}

type DoneArchivePage struct {
	Items      []DoneArchiveItem `json:"items"`
	NextCursor string            `json:"next_cursor,omitempty"`
	HasArchive bool              `json:"has_archive"`
}
