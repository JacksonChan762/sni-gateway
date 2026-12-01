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
	ingress *gateway.Server
}

func NewAccessHandler(manager *accesscontrol.Manager, geo *accesscontrol.GeoIP, ingress *gateway.Server) *AccessHandler {
	return &AccessHandler{manager: manager, geo: geo, ingress: ingress}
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
}

type accessStatus struct {
	accesscontrol.State
	Mode    string                       `json:"mode"`
	Counts  gateway.AccessStats          `json:"counts"`
	GeoIP   accesscontrol.GeoStatus      `json:"geoip"`
}

func (h *AccessHandler) status(c *fiber.Ctx) error {
	return h.sendStatus(c, h.manager.State())
}

func (h *AccessHandler) sendStatus(c *fiber.Ctx, state accesscontrol.State) error {
	return c.JSON(accessStatus{
		State: state, Mode: state.Mode(), Counts: h.ingress.AccessStats(),
		GeoIP: h.geo.Status(),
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
	}
	var settings accesscontrol.Settings
	if len(c.Body()) > 1<<20 || !parseAccessBody(c.Body(), &request) || request.Revision == 0 ||
		!parseAccessBody(request.Settings, &settings) || json.Unmarshal(request.Settings, &flags) != nil ||
		flags.Enabled == nil || flags.CountryFilter.Enabled == nil {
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

func accessError(c *fiber.Ctx, status int, message string) error {
	return c.Status(status).JSON(fiber.Map{"error": message})
}
