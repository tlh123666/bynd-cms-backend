package device

import (
	"errors"
	"io"
	"net/http"
	"net/url"

	"github.com/gin-gonic/gin"

	"bynd-cms-backend/internal/auth"
	"bynd-cms-backend/internal/httpx"
)

type Handler struct{ client *Client }

const upstreamDevices = "/api/v1/internal/cms/devices"

func NewHandler(client *Client) *Handler { return &Handler{client: client} }

func (h *Handler) List(c *gin.Context) {
	h.forward(c, upstreamDevices, c.Request.URL.Query(), nil)
}

func (h *Handler) Detail(c *gin.Context) {
	h.forward(c, upstreamDevices+"/"+url.PathEscape(c.Param("deviceId")), nil, nil)
}

func (h *Handler) FirmwareModels(c *gin.Context) {
	h.forward(c, upstreamDevices+"/firmware-models", nil, nil)
}

func (h *Handler) FirmwareReleases(c *gin.Context) {
	h.forward(c, upstreamDevices+"/firmware-releases", c.Request.URL.Query(), nil)
}

func (h *Handler) PublishFirmware(c *gin.Context) {
	if auth.ClaimsFromContext(c).Role != "R_SUPER" {
		httpx.Error(c, http.StatusForbidden, "firmware publication requires a CMS administrator")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 96<<10))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.Error(c, http.StatusRequestEntityTooLarge, "firmware metadata exceeds the request size limit")
			return
		}
		httpx.Error(c, http.StatusBadRequest, "invalid firmware metadata request")
		return
	}
	h.forward(c, upstreamDevices+"/firmware-releases", nil, body)
}

func (h *Handler) forward(c *gin.Context, path string, query url.Values, body []byte) {
	data, err := h.client.Do(c.Request.Context(), c.Request.Method, path, query, body, auth.ClaimsFromContext(c).Subject)
	if err != nil {
		var upstream *UpstreamError
		if errors.As(err, &upstream) {
			httpx.Error(c, httpx.UpstreamStatus(upstream.Status), upstream.Message)
			return
		}
		httpx.Error(c, http.StatusInternalServerError, "device request failed")
		return
	}
	httpx.Success(c, data)
}
