package piatelier

type TodoStatus string

const (
	TodoPending    TodoStatus = "pending"
	TodoInProgress TodoStatus = "in_progress"
	TodoCompleted  TodoStatus = "completed"
)

type NormalizedTodo struct {
	ID     int        `json:"id"`
	Text   string     `json:"text"`
	Status TodoStatus `json:"status"`
}

// TodosFromDetails parses classic `todo` tool details (`todos: [{id,text,done}]`)
// and task-list details (`tasks: [{id,subject,status}]`).
func TodosFromDetails(details any) ([]NormalizedTodo, bool) {
	m, ok := details.(map[string]any)
	if !ok {
		return nil, false
	}
	if rawTodos, ok := m["todos"].([]any); ok {
		out := make([]NormalizedTodo, 0, len(rawTodos))
		for _, item := range rawTodos {
			row, ok := item.(map[string]any)
			if !ok {
				return nil, false
			}
			id, okID := asInt(row["id"])
			text, okText := row["text"].(string)
			done, okDone := row["done"].(bool)
			if !okID || !okText || !okDone {
				return nil, false
			}
			st := TodoPending
			if done {
				st = TodoCompleted
			}
			out = append(out, NormalizedTodo{
				ID:     id,
				Text:   SanitizeInline(text),
				Status: st,
			})
		}
		return out, true
	}
	if rawTasks, ok := m["tasks"].([]any); ok {
		out := make([]NormalizedTodo, 0, len(rawTasks))
		for _, item := range rawTasks {
			row, ok := item.(map[string]any)
			if !ok {
				return nil, false
			}
			id, okID := asInt(row["id"])
			subject, okSubj := row["subject"].(string)
			statusStr, okStatus := row["status"].(string)
			if !okID || !okSubj || !okStatus {
				return nil, false
			}
			st := TodoStatus(statusStr)
			if st != TodoPending && st != TodoInProgress && st != TodoCompleted {
				continue
			}
			out = append(out, NormalizedTodo{
				ID:     id,
				Text:   SanitizeInline(subject),
				Status: st,
			})
		}
		return out, true
	}
	return nil, false
}
