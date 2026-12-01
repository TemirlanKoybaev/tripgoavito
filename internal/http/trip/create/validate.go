package create

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/TemirlanKoybaev/tripgoavito.git/api"
	"github.com/TemirlanKoybaev/tripgoavito.git/internal/domain/trip"
	createuc "github.com/TemirlanKoybaev/tripgoavito.git/internal/usecase/trip/create"
)

const maxBodyBytes = 1 << 20

func invalid(format string, args ...any) error {
	return &trip.ValidationError{Message: fmt.Sprintf(format, args...)}
}

func decode(w http.ResponseWriter, r *http.Request) (api.TripData, error) {
	var body api.TripData

	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		return body, invalid("cannot read request body")
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return body, invalid("body must be a JSON object")
	}
	for _, key := range []string{"user_id", "driver_id", "start_point", "end_point", "price"} {
		if isMissing(raw[key]) {
			return body, invalid("%s is required", key)
		}
	}
	for _, key := range []string{"start_point", "end_point"} {
		var point map[string]json.RawMessage
		if err := json.Unmarshal(raw[key], &point); err != nil {
			return body, invalid("%s must be an object", key)
		}
		for _, field := range []string{"latitude", "longitude"} {
			if isMissing(point[field]) {
				return body, invalid("%s.%s is required", key, field)
			}
		}
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		return body, invalid("invalid body: %v", err)
	}

	if err := createInput(body).Validate(); err != nil {
		return body, err
	}

	return body, nil
}

func isMissing(v json.RawMessage) bool {
	return len(v) == 0 || bytes.Equal(bytes.TrimSpace(v), []byte("null"))
}

func createInput(body api.TripData) createuc.Input {
	return createuc.Input{
		UserID: body.UserId, DriverID: body.DriverId, Price: body.Price,
		StartLatitude: body.StartPoint.Latitude, StartLongitude: body.StartPoint.Longitude,
		EndLatitude: body.EndPoint.Latitude, EndLongitude: body.EndPoint.Longitude,
	}
}
