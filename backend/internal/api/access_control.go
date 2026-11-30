package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"strings"
	"time"

	"sni-gateway/internal/accesscontrol"
	"sni-gateway/internal/gateway"

	"github.com/gofiber/fiber/v2"
)

type AccessHandler struct {
	manager *accesscontrol.Manager
	geo     *accesscontrol.GeoIP
	control *accesscontrol.ControlD
	ingress *gateway.Server
}

func NewAccessHandler(manager *accesscontrol.Manager, geo *accesscontrol.GeoIP, control *accesscontrol.ControlD, ingress *gateway.Server) *AccessHandler {
	return &AccessHandler{manager: manager, geo: geo, control: control, ingress: ingress}
}

func (h *AccessHandler) register(router fiber.Router) {
	routes := router.Group("/access-control", func(c *fiber.Ctx) error {
		c.Set("Cache-Control", "no-store")
		return c.Next()
	})
	routes.Get("/", h.status)
	routes.Put("/", h.update)
	routes.Get("/countries", func(c *fiber.Ctx) error { return c.JSON(accesscontrol.Countries()) })
	routes.Post("/preview", h.preview)
	routes.Post("/control-d/devices", h.devices)
	routes.Post("/control-d/sync", h.sync)
}

type accessStatus struct {
	accesscontrol.State
	Mode    string                       `json:"mode"`
	Counts  gateway.AccessStats          `json:"counts"`
	GeoIP   accesscontrol.GeoStatus      `json:"geoip"`
	Control accesscontrol.ControlDStatus `json:"control_d"`
}

func (h *AccessHandler) status(c *fiber.Ctx) error {
	return h.sendStatus(c, h.manager.State())
}

func (h *AccessHandler) sendStatus(c *fiber.Ctx, state accesscontrol.State) error {
	return c.JSON(accessStatus{
		State: state, Mode: state.Mode(), Counts: h.ingress.AccessStats(),
		GeoIP: h.geo.Status(), Control: h.control.Status(),
	})
}

func (h *AccessHandler) update(c *fiber.Ctx) error {
	var request struct {
		Revision uint64          `json:"revision"`
		Settings json.RawMessage `json:"settings"`
	}
	var flags struct {
		Enabled       *bool `json:"enabled"`
		CountryFilter struct {
			Enabled *bool `json:"enabled"`
		} `json:"country_filter"`
		ControlD struct {
			Enabled *bool `json:"enabled"`
		} `json:"control_d"`
	}
	var settings accesscontrol.Settings
	if len(c.Body()) > 1<<20 || !parseAccessBody(c.Body(), &request) || request.Revision == 0 ||
		!parseAccessBody(request.Settings, &settings) || json.Unmarshal(request.Settings, &flags) != nil ||
		flags.Enabled == nil || flags.CountryFilter.Enabled == nil || flags.ControlD.Enabled == nil {
		return accessError(c, fiber.StatusBadRequest, "provide a revision and complete access-control settings")
	}
	ctx, cancel := context.WithTimeout(c.UserContext(), 5*time.Second)
	defer cancel()
	state, err := h.manager.Update(ctx, request.Revision, settings)
	switch {
	case errors.Is(err, accesscontrol.ErrInvalidSettings):
		return accessError(c, fiber.StatusBadRequest, err.Error())
	case errors.Is(err, accesscontrol.ErrConflict):
		return accessError(c, fiber.StatusConflict, err.Error())
	case err != nil:
		return accessError(c, fiber.StatusServiceUnavailable, "could not save access-control settings")
	default:
		return h.sendStatus(c, state)
	}
}

func parseAccessBody(body []byte, result any) bool {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	return decoder.Decode(result) == nil && decoder.Decode(new(any)) == io.EOF
}

func (h *AccessHandler) preview(c *fiber.Ctx) error {
	var request struct {
		IP string `json:"ip"`
	}
	if len(c.Body()) > 1024 || !parseAccessBody(c.Body(), &request) {
		return accessError(c, fiber.StatusBadRequest, "provide an IPv4 or IPv6 address")
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(request.IP))
	if err != nil || ip.Zone() != "" {
		return accessError(c, fiber.StatusBadRequest, "provide an IPv4 or IPv6 address")
	}
	return c.JSON(h.manager.Preview(ip))
}

func (h *AccessHandler) devices(c *fiber.Ctx) error {
	devices, err := h.control.Devices(c.UserContext())
	if err != nil {
		return controlError(c, err)
	}
	return c.JSON(devices)
}

func (h *AccessHandler) sync(c *fiber.Ctx) error {
	if err := h.control.Probe(c.UserContext()); err != nil {
		return controlError(c, err)
	}
	return c.JSON(h.control.Status())
}

func controlError(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, accesscontrol.ErrControlDBusy):
		return accessError(c, fiber.StatusTooManyRequests, err.Error())
	case errors.Is(err, accesscontrol.ErrControlDToken), errors.Is(err, accesscontrol.ErrControlDDisabled):
		return accessError(c, fiber.StatusBadRequest, err.Error())
	default:
		return accessError(c, fiber.StatusBadGateway, err.Error())
	}
}

func accessError(c *fiber.Ctx, status int, message string) error {
	return c.Status(status).JSON(fiber.Map{"error": message})
}
