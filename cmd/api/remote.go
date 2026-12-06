package api

import (
	"context"

	remote "github.com/gavindsouza/weg/internal/remote/site"
)

// RemoteResult wraps the result for consistent interface with local API
type RemoteResult struct {
	Success bool
	Data    any
	Error   string
}

// remoteGetDoc fetches a single document via HTTP
func remoteGetDoc(ctx context.Context, client *remote.Client, doctype, name string) (*RemoteResult, error) {
	data, err := client.GetDoc(ctx, doctype, name)
	if err != nil {
		return &RemoteResult{Success: false, Error: err.Error()}, nil
	}
	return &RemoteResult{Success: true, Data: data}, nil
}

// remoteGetList fetches a list of documents via HTTP
func remoteGetList(ctx context.Context, client *remote.Client, doctype string, filters map[string]any, fields []string, limit int, orderBy string) (*RemoteResult, error) {
	// Convert filters to map[string]any
	var filtersIface map[string]any
	if filters != nil {
		filtersIface = make(map[string]any)
		for k, v := range filters {
			filtersIface[k] = v
		}
	}

	data, err := client.GetList(ctx, doctype, filtersIface, fields, limit)
	if err != nil {
		return &RemoteResult{Success: false, Error: err.Error()}, nil
	}
	return &RemoteResult{Success: true, Data: data}, nil
}

// remoteCreate creates a new document via HTTP
func remoteCreate(ctx context.Context, client *remote.Client, doctype string, doc map[string]any) (*RemoteResult, error) {
	// Convert to map[string]any
	docIface := make(map[string]any)
	for k, v := range doc {
		docIface[k] = v
	}

	data, err := client.InsertDoc(ctx, doctype, docIface)
	if err != nil {
		return &RemoteResult{Success: false, Error: err.Error()}, nil
	}
	return &RemoteResult{Success: true, Data: data}, nil
}

// remoteUpdate updates an existing document via HTTP. A modified in the
// payload is the value the update was based on; without one the update is
// based on the document as the site holds it now, as Frappe treats a PUT
// that carries no modified.
func remoteUpdate(ctx context.Context, client *remote.Client, doctype, name string, doc map[string]any) (*RemoteResult, error) {
	modified, _ := doc["modified"].(string)
	if modified == "" {
		current, err := client.GetDoc(ctx, doctype, name)
		if err != nil {
			return &RemoteResult{Success: false, Error: err.Error()}, nil
		}
		modified, _ = current["modified"].(string)
	}
	data, err := client.UpdateDoc(ctx, doctype, name, doc, modified)
	if err != nil {
		return &RemoteResult{Success: false, Error: err.Error()}, nil
	}
	return &RemoteResult{Success: true, Data: data}, nil
}

// remoteDelete deletes a document via HTTP
func remoteDelete(ctx context.Context, client *remote.Client, doctype, name string) (*RemoteResult, error) {
	err := client.DeleteDoc(ctx, doctype, name)
	if err != nil {
		return &RemoteResult{Success: false, Error: err.Error()}, nil
	}
	return &RemoteResult{Success: true, Data: "deleted"}, nil
}

// remoteCall invokes a whitelisted method via HTTP
func remoteCall(ctx context.Context, client *remote.Client, method string, args map[string]any) (*RemoteResult, error) {
	// Convert to map[string]any
	argsIface := make(map[string]any)
	for k, v := range args {
		argsIface[k] = v
	}

	data, err := client.CallMethod(ctx, method, argsIface)
	if err != nil {
		return &RemoteResult{Success: false, Error: err.Error()}, nil
	}
	return &RemoteResult{Success: true, Data: data}, nil
}
