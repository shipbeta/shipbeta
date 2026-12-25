package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/shipbeta/shipbeta/internal/auth"
	"github.com/shipbeta/shipbeta/internal/devices"
	"github.com/shipbeta/shipbeta/internal/install"
	"github.com/shipbeta/shipbeta/internal/store"
)

type Device struct {
	ID          uuid.UUID  `json:"id"`
	UDID        string     `json:"udid"`
	Name        string     `json:"name"`
	Model       string     `json:"model"`
	TesterEmail string     `json:"testerEmail,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	ExportedAt  *time.Time `json:"exportedAt,omitempty" doc:"When it was first exported for Apple. Left out for new devices."`
}

func (a *API) deviceRoutes(h huma.API) {
	register(h, op{"list-devices", http.MethodGet, "/devices", "List registered iPhones and iPads, newest first", auth.Developer, 0}, a.listDevices)
	register(h, op{"rename-device", http.MethodPut, "/devices/{id}", "Rename a device", auth.Developer, 0}, a.renameDevice)
	register(h, op{"delete-device", http.MethodDelete, "/devices/{id}", "Delete a device", auth.Developer, 0}, a.deleteDevice)
	register(h, op{"export-devices", http.MethodPost, "/device-export", "Export devices as the file Apple's \"Register Multiple Devices\" page reads", auth.Developer, 0}, a.exportDevices)
	register(h, op{"get-device-link", http.MethodGet, "/device-link", "Get the link where people register a device", auth.Developer, 0}, a.getDeviceLink)
	register(h, op{"create-device-link", http.MethodPost, "/device-link", "Create the registration link, replacing the old one", auth.Developer, 0}, a.createDeviceLink)
	register(h, op{"delete-device-link", http.MethodDelete, "/device-link", "Turn off the registration link", auth.Developer, 0}, a.deleteDeviceLink)
}

func (a *API) listDevices(ctx context.Context, _ *struct{}) (*struct{ Body []Device }, error) {
	rows, err := a.Store.ListDevices(ctx, callerFrom(ctx).OrgID)
	if err != nil {
		return nil, a.fail("listing devices", err)
	}
	out := &struct{ Body []Device }{[]Device{}}
	for _, r := range rows {
		d := r.Device
		out.Body = append(out.Body, Device{ID: d.ID, UDID: d.Udid, Name: d.Name, Model: devices.ModelName(d.Product),
			TesterEmail: r.TesterEmail, CreatedAt: d.CreatedAt, ExportedAt: d.ExportedAt})
	}
	return out, nil
}

type renameDeviceInput struct {
	ID   uuid.UUID `path:"id"`
	Body struct {
		Name string `json:"name" minLength:"1" maxLength:"50"`
	}
}

func (a *API) renameDevice(ctx context.Context, in *renameDeviceInput) (*struct{}, error) {
	name := strings.TrimSpace(in.Body.Name)
	if name == "" {
		return nil, huma.Error422UnprocessableEntity("Enter a name.")
	}
	n, err := a.Store.RenameDevice(ctx, store.RenameDeviceParams{OrgID: callerFrom(ctx).OrgID, ID: in.ID, Name: name})
	return nil, a.changed("renaming device", n, err)
}

func (a *API) deleteDevice(ctx context.Context, in *idInput) (*struct{}, error) {
	n, err := a.Store.DeleteDevice(ctx, store.DeleteDeviceParams{OrgID: callerFrom(ctx).OrgID, ID: in.ID})
	return nil, a.changed("deleting device", n, err)
}

type exportInput struct {
	Body struct {
		OnlyNew bool `json:"onlyNew,omitempty" doc:"Leave out devices that were exported before"`
	}
}

type exportOutput struct {
	Body struct {
		Count   int    `json:"count"`
		Content string `json:"content" doc:"Save this as a .txt file"`
	}
}

func (a *API) exportDevices(ctx context.Context, in *exportInput) (*exportOutput, error) {
	rows, err := a.Store.ExportDevices(ctx, store.ExportDevicesParams{OrgID: callerFrom(ctx).OrgID, OnlyNew: in.Body.OnlyNew})
	if err != nil {
		return nil, a.fail("exporting devices", err)
	}
	lines := make([][2]string, len(rows))
	for i, d := range rows {
		lines[i] = [2]string{d.Udid, d.Name + " (" + devices.ModelName(d.Product) + ")"}
	}
	out := &exportOutput{}
	out.Body.Count, out.Body.Content = len(rows), devices.Export(lines)
	return out, nil
}

type deviceLinkOutput struct {
	Body struct {
		URL string `json:"url,omitempty" doc:"Left out when there is no link"`
	}
}

func (a *API) deviceLink(slug string) *deviceLinkOutput {
	out := &deviceLinkOutput{}
	out.Body.URL = a.Install.DeviceLinkURL(slug)
	return out
}

func (a *API) getDeviceLink(ctx context.Context, _ *struct{}) (*deviceLinkOutput, error) {
	l, err := a.Store.GetDeviceLink(ctx, callerFrom(ctx).OrgID)
	if store.IsNotFound(err) {
		return &deviceLinkOutput{}, nil
	} else if err != nil {
		return nil, a.fail("loading device link", err)
	}
	return a.deviceLink(l.Slug), nil
}

func (a *API) createDeviceLink(ctx context.Context, _ *struct{}) (*deviceLinkOutput, error) {
	l, err := a.Store.SetDeviceLink(ctx, store.SetDeviceLinkParams{OrgID: callerFrom(ctx).OrgID, Slug: install.NewSlug()})
	if err != nil {
		return nil, a.fail("creating device link", err)
	}
	return a.deviceLink(l.Slug), nil
}

func (a *API) deleteDeviceLink(ctx context.Context, _ *struct{}) (*struct{}, error) {
	if err := a.Store.DeleteDeviceLink(ctx, callerFrom(ctx).OrgID); err != nil {
		return nil, a.fail("deleting device link", err)
	}
	return nil, nil
}
