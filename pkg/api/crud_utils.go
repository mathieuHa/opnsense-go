package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/browningluke/opnsense-go/pkg/errs"
)

// itemPath appends id to endpoint as a single escaped path segment, rejecting IDs that could change the path.
func itemPath(endpoint, id string) (string, error) {
	if id == "." || id == ".." || strings.ContainsAny(id, "/\\") {
		return "", fmt.Errorf("invalid resource ID %q", id)
	}
	return endpoint + "/" + url.PathEscape(id), nil
}

func resourceWrap[K any](monad string, resource K) map[string]K {
	path := strings.Split(monad, ".")
	return map[string]K{
		path[len(path)-1]: resource,
	}
}

func resourceUnwrap[K any](monad string, resource K, reqData map[string]json.RawMessage) error {
	path := strings.Split(monad, ".")
	wrapped, ok := reqData[path[0]]
	for _, key := range path[1:] {
		var inner map[string]json.RawMessage
		if !ok || json.Unmarshal(wrapped, &inner) != nil {
			return errs.NewNotFoundError()
		}
		wrapped, ok = inner[key]
	}
	if !ok || len(wrapped) == 0 {
		// Upstream returned 200 but the response did not include the
		// configured monad — treat as not-found.
		return errs.NewNotFoundError()
	}

	if err := json.Unmarshal(wrapped, resource); err != nil {
		return err
	}

	return nil
}

func set[K any](c *Client, ctx context.Context, opts ReqOpts, resource *K, endpoint string) (string, error) {
	// Since the OPNsense controller has to be reconfigured after every change, locking the mutex prevents
	// the API from being written to while it's reconfiguring, which results in data loss.
	if err := GlobalMutexKV.Lock(clientMutexKey, ctx); err != nil {
		return "", err
	}
	defer GlobalMutexKV.Unlock(clientMutexKey, ctx)

	// Wrap resource
	wrapped := resourceWrap(opts.Monad, resource)

	// Make request to OPNsense
	respJson := &addResp{}
	err := c.doRequest(ctx, "POST", endpoint, wrapped, respJson)
	if err != nil {
		return "", err
	}

	// Validate result
	if respJson.Result != "saved" {
		return "", fmt.Errorf("resource not changed. result: %s. errors: %s", respJson.Result, respJson.Validations)
	}

	// Reconfigure (i.e. restart) the OPNsense service
	err = c.ReconfigureService(ctx, opts.ReconfigureEndpoint)
	if err != nil {
		return respJson.UUID, err
	}

	return respJson.UUID, nil
}

func get(c *Client, ctx context.Context, endpoint string) (map[string]json.RawMessage, error) {
	// Get generic data
	var reqData map[string]json.RawMessage

	// Make request to OPNsense
	err := c.doRequest(ctx, "GET", endpoint, nil, &reqData)

	// Handle request errors
	if err != nil {
		switch err.(type) {
		case *json.UnmarshalTypeError:
			// Handle unmarshal error (means ID is invalid, or was deleted upstream)
			return nil, errs.NewNotFoundError()
		}
		return nil, err
	}

	return reqData, err
}

func Add[K any](c *Client, ctx context.Context, opts ReqOpts, resource *K) (string, error) {
	return set(c, ctx, opts, resource, opts.AddEndpoint)
}

func Update[K any](c *Client, ctx context.Context, opts ReqOpts, resource *K, id string) error {
	endpoint, err := itemPath(opts.UpdateEndpoint, id)
	if err != nil {
		return err
	}
	_, err = set(c, ctx, opts, resource, endpoint)
	return err
}

func Get[K any](c *Client, ctx context.Context, opts ReqOpts, resource *K, id string) (*K, error) {
	endpoint, err := itemPath(opts.GetEndpoint, id)
	if err != nil {
		return nil, err
	}
	reqData, err := get(c, ctx, endpoint)
	if err != nil {
		return nil, err
	}

	// Unwrap json
	err = resourceUnwrap(opts.Monad, resource, reqData)
	if err != nil {
		return nil, err
	}
	if opts.RequiredKey != "" && !hasKey(opts.Monad, opts.RequiredKey, reqData) {
		return nil, errs.NewNotFoundError()
	}

	return resource, nil
}

func hasKey(monad, key string, reqData map[string]json.RawMessage) bool {
	var obj map[string]json.RawMessage
	if resourceUnwrap(monad, &obj, reqData) != nil {
		return false
	}
	_, ok := obj[key]
	return ok
}

func GetFilter[K any](c *Client, ctx context.Context, opts ReqOpts, resource *K, key string) (*K, error) {
	// Get resource data
	reqData, err := get(c, ctx, opts.GetEndpoint)
	if err != nil {
		return nil, err
	}

	// Find key in returned list
	for i, _ := range reqData {
		if i == key {
			if err := json.Unmarshal(reqData[i], resource); err != nil {
				return nil, err
			}
			return resource, nil
		}
	}

	// If loop exits without match, key doesn't exist in list
	return nil, errs.NewNotFoundError()
}

func GetAll[K any](c *Client, ctx context.Context, opts ReqOpts, resources []K) ([]K, error) {
	// Get resource data
	reqData, err := get(c, ctx, opts.GetEndpoint)
	if err != nil {
		return nil, err
	}

	// Find key in returned list
	for key := range reqData {
		r := new(K)
		if err := json.Unmarshal(reqData[key], r); err != nil {
			return nil, err
		}

		resources = append(resources, *r)
	}

	if len(resources) == 0 {
		// If no resources returned, exit with NotFound error
		return nil, errs.NewNotFoundError()
	}

	return resources, nil
}

func Delete(c *Client, ctx context.Context, opts ReqOpts, id string) error {
	endpoint, err := itemPath(opts.DeleteEndpoint, id)
	if err != nil {
		return err
	}

	// Since the OPNsense controller has to be reconfigured after every change, locking the mutex prevents
	// the API from being written to while it's reconfiguring, which results in data loss.
	if err := GlobalMutexKV.Lock(clientMutexKey, ctx); err != nil {
		return err
	}
	defer GlobalMutexKV.Unlock(clientMutexKey, ctx)

	respJson := &deleteResp{}
	err = c.doRequest(ctx, "POST", endpoint, nil, respJson)
	if err != nil {
		return err
	}

	// Validate that override was deleted
	if respJson.Result == "not found" {
		return nil
	}
	if respJson.Result != "deleted" {
		return fmt.Errorf("resource not deleted. result: %s", respJson.Result)
	}

	// Reconfigure (i.e. restart) the OPNsense service
	err = c.ReconfigureService(ctx, opts.ReconfigureEndpoint)
	if err != nil {
		return err
	}

	return nil
}
