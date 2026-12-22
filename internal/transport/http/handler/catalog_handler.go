package handler

import (
	"net/http"
	"strconv"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/domain/location"
	"github.com/bus-tracker/api/internal/domain/route"
	"github.com/bus-tracker/api/internal/service"
	"github.com/bus-tracker/api/internal/transport/http/dto"
	"github.com/bus-tracker/api/internal/transport/http/middleware"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type CatalogHandler struct {
	catalog *service.CatalogService
	locSvc  *service.LocationService
}

func NewCatalogHandler(catalog *service.CatalogService, locSvc *service.LocationService) *CatalogHandler {
	return &CatalogHandler{catalog: catalog, locSvc: locSvc}
}

func (h *CatalogHandler) ListRoutes(c *gin.Context) {
	status := parseCatalogStatus(c.DefaultQuery("status", "active"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))

	routes, err := h.catalog.ListRoutes(c.Request.Context(), status, limit, offset)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	resp := make([]dto.RouteResponse, len(routes))
	for i, r := range routes {
		resp[i] = dto.ToRouteResponse(r, false)
	}
	c.JSON(http.StatusOK, gin.H{"routes": resp})
}

func (h *CatalogHandler) GetRoute(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid route ID.")
		return
	}
	includePending := false
	if c.Query("include_pending") == "true" {
		if p, ok := middleware.GetPrincipal(c); ok && p.Role.IsModeratorOrAdmin() {
			includePending = true
		}
	}
	rt, err := h.catalog.GetRoute(c.Request.Context(), id, includePending)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.ToRouteResponse(rt, true))
}

func (h *CatalogHandler) CreateRoute(c *gin.Context) {
	p, _ := middleware.GetPrincipal(c)
	var req dto.CreateRouteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		dto.WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Invalid route payload.")
		return
	}
	coords := make([]route.Coord, len(req.Path.Coordinates))
	for i, pt := range req.Path.Coordinates {
		coords[i] = route.Coord{Lng: pt[0], Lat: pt[1]}
	}
	rt, err := h.catalog.CreateRoute(c.Request.Context(), p.SubjectID, req.Code, req.Name, coords)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.JSON(http.StatusCreated, dto.ToRouteResponse(rt, true))
}

func (h *CatalogHandler) UpdateRoute(c *gin.Context) {
	p, _ := middleware.GetPrincipal(c)
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid route ID.")
		return
	}
	var req dto.UpdateRouteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		dto.WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Invalid route update payload.")
		return
	}
	rt, err := h.catalog.UpdateRoute(c.Request.Context(), id, p.SubjectID, p.Role, req.Code, req.Name)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.ToRouteResponse(rt, true))
}

func (h *CatalogHandler) AddStop(c *gin.Context) {
	p, _ := middleware.GetPrincipal(c)
	routeID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid route ID.")
		return
	}
	var req dto.CreateStopRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		dto.WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Invalid stop payload.")
		return
	}
	st, err := h.catalog.AddStop(c.Request.Context(), routeID, p.SubjectID, req.Name, req.Lat, req.Lng, req.SequenceOrder)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.JSON(http.StatusCreated, dto.ToStopResponse(st))
}

func (h *CatalogHandler) UpdateStop(c *gin.Context) {
	p, _ := middleware.GetPrincipal(c)
	stopID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid stop ID.")
		return
	}
	var req dto.UpdateStopRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		dto.WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Invalid stop update payload.")
		return
	}
	st, err := h.catalog.UpdateStop(c.Request.Context(), stopID, p.SubjectID, p.Role, req.Name, req.Lat, req.Lng, req.SequenceOrder)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.ToStopResponse(st))
}

func (h *CatalogHandler) ListBusesByRoute(c *gin.Context) {
	routeID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid route ID.")
		return
	}
	status := parseCatalogStatus(c.DefaultQuery("status", "active"))
	buses, err := h.catalog.ListBusesByRoute(c.Request.Context(), routeID, status)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	resp := make([]dto.BusResponse, len(buses))
	for i, b := range buses {
		var posPtr *location.PublishedPosition
		if pos, perr := h.locSvc.GetLatestPosition(c.Request.Context(), b.ID); perr == nil {
			posPtr = &pos
		}
		resp[i] = dto.ToBusResponse(b, posPtr)
	}
	c.JSON(http.StatusOK, gin.H{"buses": resp})
}

func (h *CatalogHandler) CreateBus(c *gin.Context) {
	p, _ := middleware.GetPrincipal(c)
	routeID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid route ID.")
		return
	}
	var req dto.CreateBusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		dto.WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Invalid bus payload.")
		return
	}
	b, err := h.catalog.CreateBus(c.Request.Context(), routeID, p.SubjectID, req.Label)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.JSON(http.StatusCreated, dto.ToBusResponse(b, nil))
}

func (h *CatalogHandler) GetBus(c *gin.Context) {
	busID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid bus ID.")
		return
	}
	b, err := h.catalog.GetBus(c.Request.Context(), busID)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	var posPtr *location.PublishedPosition
	if pos, perr := h.locSvc.GetLatestPosition(c.Request.Context(), b.ID); perr == nil {
		posPtr = &pos
	}
	c.JSON(http.StatusOK, dto.ToBusResponse(b, posPtr))
}

func (h *CatalogHandler) UpdateBus(c *gin.Context) {
	p, _ := middleware.GetPrincipal(c)
	busID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		dto.WriteError(c, http.StatusBadRequest, "INVALID_ID", "Invalid bus ID.")
		return
	}
	var req dto.UpdateBusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		dto.WriteError(c, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Invalid bus update payload.")
		return
	}
	b, err := h.catalog.UpdateBus(c.Request.Context(), busID, p.SubjectID, p.Role, req.Label)
	if err != nil {
		dto.WriteDomainError(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.ToBusResponse(b, nil))
}

func parseCatalogStatus(raw string) domain.Status {
	switch raw {
	case "pending":
		return domain.StatusPending
	case "active":
		return domain.StatusActive
	default:
		return domain.StatusActive
	}
}