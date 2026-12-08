package mcp

import (
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/connectionpolicy"
	"github.com/akira-init1/ChannelTerm/internal/core/device"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

// jsonSchema is the recursive JSON Schema subset required to describe every
// structured ChannelTerm Tool result exposed over MCP.
type jsonSchema struct {
	Const      any                   `json:"const,omitempty"`
	AnyOf      []jsonSchema          `json:"anyOf,omitempty"`
	Type       string                `json:"type"`
	Properties map[string]jsonSchema `json:"properties,omitempty"`
	Required   []string              `json:"required,omitempty"`
	Items      *jsonSchema           `json:"items,omitempty"`
	Enum       []string              `json:"enum,omitempty"`
	Format     string                `json:"format,omitempty"`
}

// terminalOutputSchema returns the public result contract for one exposed MCP
// name. Aliases intentionally share the same result schema as their target.
func terminalOutputSchema(name string) (jsonSchema, bool) {
	var schema jsonSchema
	switch name {
	case "authorization_request":
		record := objectSchema(map[string]jsonSchema{
			"request_id": stringSchema(), "version": integerSchema(), "state": stringSchema(), "pending_deadline": stringSchema(),
			"permission_saved": booleanSchema(), "access": stringSchema("not_granted", "blocked", "effective", "verified_connect_required"),
		}, "request_id", "version", "state", "pending_deadline", "permission_saved", "access")
		schema = objectSchema(map[string]jsonSchema{"request": record}, "request")
	case "channel_connect":
		schema = objectSchema(map[string]jsonSchema{"channel_id": stringSchema(), "reused": booleanSchema()}, "channel_id", "reused")
	case "channel_list", "channel_info":
		record := objectSchema(map[string]jsonSchema{
			"id": stringSchema(), "name": stringSchema(), "type": stringSchema("terminal"), "backend": stringSchema("serial", "ssh"),
			"capabilities": arraySchema(stringSchema()), "permissions": arraySchema(stringSchema()), "state": stringSchema(), "availability": stringSchema(),
		}, "id", "name", "type", "backend", "capabilities", "permissions", "state", "availability")
		if name == "channel_list" {
			schema = objectSchema(map[string]jsonSchema{"channels": arraySchema(record)}, "channels")
		} else {
			schema = objectSchema(map[string]jsonSchema{"channel": record}, "channel")
		}
	case "host_idle_status":
		schema = objectSchema(map[string]jsonSchema{"policy": objectSchema(map[string]jsonSchema{
			"mode": stringSchema(), "origin": stringSchema(), "session_timeout_ms": integerSchema(), "exit_timeout_ms": integerSchema(), "background_switch": booleanSchema(), "draining": booleanSchema(), "truncated": booleanSchema(),
			"sessions": arraySchema(objectSchema(map[string]jsonSchema{"session_id": stringSchema(), "reference": stringSchema(), "reason": stringSchema(), "idle_since": stringSchema()}, "session_id", "reference", "reason")),
		}, "mode", "origin", "session_timeout_ms", "exit_timeout_ms", "draining", "sessions", "truncated")}, "policy")
	case "terminal_control":
		result := objectSchema(map[string]jsonSchema{
			"session_id": stringSchema(), "version": stringSchema(), "operation_id": stringSchema(),
			"status": stringSchema(), "reason": stringSchema("user_interrupted", "control_expired"), "recovery": stringSchema(),
			"requested_by": clientIdentitySchema(), "retry_allowed": {Type: "boolean", Const: false},
		}, "session_id", "version", "status", "reason", "recovery", "retry_allowed")
		result.AnyOf = []jsonSchema{
			objectSchema(map[string]jsonSchema{"status": stringSchema("stopping"), "recovery": stringSchema("pending", "session_closing")}),
			objectSchema(map[string]jsonSchema{"status": stringSchema("taken_over"), "recovery": stringSchema("restored")}),
			objectSchema(map[string]jsonSchema{"status": stringSchema("failed"), "recovery": stringSchema("session_closed", "close_failed", "close_unknown")}),
		}
		schema = objectSchema(map[string]jsonSchema{
			"action":  stringSchema(),
			"proof":   controlProofSchema(),
			"control": objectSchema(map[string]jsonSchema{"session_id": stringSchema(), "version": stringSchema(), "operation_id": stringSchema(), "state": stringSchema(), "client": clientIdentitySchema(), "ai_paused": booleanSchema(), "writable": booleanSchema(), "manual_only": booleanSchema(), "waiting": booleanSchema(), "expires_at": stringSchema()}, "version"),
			"result":  result,
		}, "action")
	case "file_transfer_list":
		schema = objectSchema(map[string]jsonSchema{"transfers": arraySchema(objectSchema(map[string]jsonSchema{
			"stop_reason": stringSchema(), "transfer_id": stringSchema(), "session_id": stringSchema(), "session_transfer_id": stringSchema(), "client": clientIdentitySchema(), "transport": stringSchema(), "direction": stringSchema(), "state": stringSchema(), "phase": stringSchema(), "bytes": integerSchema(), "total_bytes": integerSchema(),
		}, "transfer_id", "transport", "direction", "state", "phase", "bytes", "total_bytes"))}, "transfers")
	case "client_instance":
		schema = objectSchema(map[string]jsonSchema{"action": stringSchema(), "instance": instanceSchema(), "instances": arraySchema(instanceSchema()), "credential": objectSchema(map[string]jsonSchema{"id": stringSchema(), "secret": stringSchema()}, "id", "secret"), "use": instanceUseSchema(), "ended": booleanSchema(), "delegation": stringSchema()}, "action")
	case "file_transfer":
		schema = objectSchema(map[string]jsonSchema{"status": objectSchema(map[string]jsonSchema{
			"stop_reason": stringSchema(), "client": clientIdentitySchema(), "session_id": stringSchema(), "transfer_id": stringSchema(), "state": stringSchema(), "phase": stringSchema(), "transport": stringSchema(), "mode": stringSchema(),
			"wire_mode": stringSchema(), "selection_reason": stringSchema(), "resolved_path": stringSchema(), "session_transfer_id": stringSchema(), "current_file": stringSchema(),
			"bytes": integerSchema(), "total_bytes": integerSchema(), "files_verified": integerSchema(), "files_total": integerSchema(),
			"current_bytes": integerSchema(), "current_total": integerSchema(),
			"sha256": stringSchema(), "checksum_scope": stringSchema(), "error": stringSchema(), "record_warning": stringSchema(),
		}, "transfer_id", "state", "phase", "transport", "mode", "bytes", "total_bytes", "files_verified", "files_total")})
		schema.Properties["transfer"] = objectSchema(map[string]jsonSchema{
			"stop_reason": stringSchema(), "transfer_id": stringSchema(), "transport": stringSchema(), "direction": stringSchema(), "state": stringSchema(), "phase": stringSchema(), "client": clientIdentitySchema(), "bytes": integerSchema(), "total_bytes": integerSchema(),
		}, "transfer_id", "transport", "direction", "state", "phase", "bytes", "total_bytes")
		schema.AnyOf = []jsonSchema{objectSchema(nil, "status"), objectSchema(nil, "transfer")}
	case "debug_overview":
		schema = objectSchema(map[string]jsonSchema{"observed_at": dateTimeSchema(), "operations": arraySchema(debugObservationSchema())}, "observed_at", "operations")
	case "debug_observation_register", "debug_observation_report":
		schema = objectSchema(map[string]jsonSchema{"operation": debugObservationSchema()}, "operation")
	case "terminal_enter_uboot":
		schema = objectSchema(map[string]jsonSchema{
			"operation_id": stringSchema(), "session_id": stringSchema(), "status": stringSchema(),
			"output_start": integerSchema(), "output_end": integerSchema(), "countdown_cursor": integerSchema(), "prompt_cursor": integerSchema(),
			"bytes_written": integerSchema(), "elapsed_ms": integerSchema(), "dropped": booleanSchema(), "diagnostic_id": stringSchema(), "diagnostic_error": stringSchema(),
			"countdown_matched": booleanSchema(), "prompt_matched": booleanSchema(), "record_warning": stringSchema(),
		}, "operation_id", "session_id", "status", "output_start", "output_end", "countdown_cursor", "prompt_cursor", "countdown_matched", "prompt_matched", "bytes_written", "elapsed_ms", "dropped")
	case "terminal_export_diagnostics":
		schema = objectSchema(map[string]jsonSchema{"diagnostic_id": stringSchema(), "size": integerSchema(), "sha256": stringSchema(), "expires_at": dateTimeSchema()}, "diagnostic_id", "size", "sha256", "expires_at")
	case "terminal_read_diagnostic":
		schema = objectSchema(map[string]jsonSchema{"data": stringSchema(), "encoding": stringSchema("base64"), "next": integerSchema(), "bytes_read": integerSchema(), "eof": booleanSchema(), "size": integerSchema(), "sha256": stringSchema()}, "data", "encoding", "next", "bytes_read", "eof", "size", "sha256")
	case "debug_bridge_list":
		schema = objectSchema(map[string]jsonSchema{"bridges": arraySchema(objectSchema(map[string]jsonSchema{
			"bridge_id": stringSchema(), "session_id": stringSchema(), "session_ref": stringSchema(),
			"target": stringSchema(), "address": stringSchema(), "port": integerSchema(),
			"state":      stringSchema("listening", "connected", "disconnected", "recovering"),
			"expires_at": dateTimeSchema(), "auto_keepalive": booleanSchema(),
		}, "bridge_id", "session_id", "session_ref", "target", "address", "port", "state", "expires_at", "auto_keepalive"))}, "bridges")
	case "debug_bridge_report":
		schema = objectSchema(map[string]jsonSchema{"bridge_id": stringSchema(), "sequence": integerSchema()}, "bridge_id", "sequence")
	case "debug_bridge_start":
		schema = objectSchema(map[string]jsonSchema{"status": bridgeStatusSchema(), "connection": objectSchema(map[string]jsonSchema{"address": stringSchema(), "fingerprint": stringSchema(), "token": stringSchema()}, "address", "fingerprint", "token")}, "status", "connection")
	case "debug_bridge_status", "debug_bridge_renew", "debug_bridge_close", "debug_bridge_restore":
		schema = objectSchema(map[string]jsonSchema{"status": bridgeStatusSchema()}, "status")
	case "debug_start", "debug_stop":
		schema = objectSchema(map[string]jsonSchema{"status": debugStatusSchema()}, "status")
	case "debug_command":
		schema = objectSchema(map[string]jsonSchema{"record": objectSchema(nil)}, "record")
	case "debug_events":
		schema = objectSchema(map[string]jsonSchema{"status": debugStatusSchema(), "events": arraySchema(objectSchema(nil)), "next": integerSchema()}, "status", "events", "next")
	case "terminal_list_serial_ports":
		schema = objectSchema(map[string]jsonSchema{"ports": arraySchema(serialPortSchema())}, "ports")
	case "terminal_list_devices":
		schema = objectSchema(map[string]jsonSchema{
			"devices":      arraySchema(deviceSchema()),
			"scan_state":   stringSchema(string(device.ScanCurrent), string(device.ScanFailed), string(device.ScanStale), string(device.ScanUnknown)),
			"last_scan_at": stringSchema(),
		}, "devices", "scan_state", "last_scan_at")
	case "terminal_read_device_events", "terminal_wait_device_event":
		schema = cursorChunkSchema(deviceEventSchema())
	case "terminal_get_connection_decision":
		schema = connectionDecisionSchema()
	case "terminal_open_serial":
		schema = objectSchema(map[string]jsonSchema{
			"session_id":  stringSchema(),
			"session_ref": stringSchema(),
			"reused":      booleanSchema(),
		}, "session_id", "session_ref", "reused")
	case "terminal_list_sessions":
		schema = objectSchema(map[string]jsonSchema{"sessions": arraySchema(sessionSummarySchema())}, "sessions")
	case "terminal_read", "terminal_wait":
		schema = objectSchema(map[string]jsonSchema{
			"registration_generation": stringSchema(),
			"data":                    stringSchema(),
			"encoding":                stringSchema("utf8", "hex", "base64"),
			"bytes_read":              integerSchema(),
			"next":                    integerSchema(),
			"dropped":                 booleanSchema(),
		}, "data", "encoding", "bytes_read", "next", "dropped")
	case "terminal_read_activity", "terminal_wait_activity":
		schema = cursorChunkSchema(activityEventSchema())
		schema.Properties["registration_generation"] = stringSchema()
	case "terminal_session_events":
		schema = cursorChunkSchema(sessionEventSchema())
		schema.Properties["registration_generation"] = stringSchema()
	case "terminal_wait_file_transfer":
		schema = fileTransferResultSchema()
		schema.Properties["registration_generation"] = stringSchema()
	case "terminal_session_attach":
		schema = objectSchema(map[string]jsonSchema{"attached": booleanSchema(), "session_id": stringSchema(), "session_ref": stringSchema()}, "attached", "session_id", "session_ref")
		schema.Properties["registration_generation"] = stringSchema()
	case "terminal_session_detach":
		schema = objectSchema(map[string]jsonSchema{"detached": booleanSchema(), "session_id": stringSchema(), "session_ref": stringSchema()}, "detached", "session_id", "session_ref")
	case "terminal_report_file_transfer":
		schema = objectSchema(map[string]jsonSchema{"published": booleanSchema()}, "published")
	case "terminal_exec":
		schema = objectSchema(map[string]jsonSchema{
			"session_id":     stringSchema(),
			"command_id":     stringSchema(),
			"record_warning": stringSchema(),
			"exit_code":      integerSchema(),
			"output_start":   integerSchema(),
			"output_end":     integerSchema(),
		}, "session_id", "command_id", "exit_code", "output_start", "output_end")
	case "terminal_write", "terminal_write_leased":
		schema = objectSchema(map[string]jsonSchema{"bytes_written": integerSchema()}, "bytes_written")
	case "terminal_acquire_lease", "terminal_renew_lease":
		schema = leaseSchema()
	case "terminal_begin_file_transfer_cancel":
		schema = objectSchema(map[string]jsonSchema{
			"active":     booleanSchema(),
			"request_id": stringSchema(),
			"state":      stringSchema("inactive", "confirming"),
		}, "active", "request_id", "state")
	case "terminal_resolve_file_transfer_cancel":
		schema = objectSchema(map[string]jsonSchema{
			"state":       stringSchema("resumed", "cancelled", "completed", "expired"),
			"transferred": integerSchema(),
			"total":       integerSchema(),
			"percent":     numberSchema(),
		}, "state", "transferred", "total", "percent")
	case "terminal_file_transfer_checkpoint":
		schema = objectSchema(map[string]jsonSchema{
			"action": stringSchema(string(app.FileTransferContinue), string(app.FileTransferCancel)),
		}, "action")
	case "terminal_release_lease":
		schema = objectSchema(map[string]jsonSchema{"released": booleanSchema()}, "released")
	case "terminal_close":
		schema = objectSchema(map[string]jsonSchema{
			"session_id":  stringSchema(),
			"session_ref": stringSchema(),
			"closed":      booleanSchema(),
		}, "session_id", "session_ref", "closed")
	default:
		return jsonSchema{}, false
	}
	return schema, true
}

func serialPortSchema() jsonSchema {
	return objectSchema(map[string]jsonSchema{
		"name":         stringSchema(),
		"vid":          stringSchema(),
		"pid":          stringSchema(),
		"usb_serial":   stringSchema(),
		"manufacturer": stringSchema(),
		"product":      stringSchema(),
		"usb_path":     stringSchema(),
	}, "name", "vid", "pid", "usb_serial", "manufacturer", "product", "usb_path")
}

func deviceSchema() jsonSchema {
	return objectSchema(map[string]jsonSchema{
		"device_id":       stringSchema(),
		"identity_method": stringSchema("usb_serial", "usb_path", "runtime"),
		"persistent":      booleanSchema(),
		"transport":       stringSchema(),
		"endpoint":        stringSchema(),
		"state":           stringSchema(string(device.StatePresent)),
		"vid":             stringSchema(),
		"pid":             stringSchema(),
		"usb_serial":      stringSchema(),
		"manufacturer":    stringSchema(),
		"product":         stringSchema(),
		"usb_path":        stringSchema(),
		"first_seen":      dateTimeSchema(),
		"last_seen":       dateTimeSchema(),
	}, "device_id", "identity_method", "persistent", "transport", "endpoint", "state", "vid", "pid", "usb_serial", "manufacturer", "product", "usb_path", "first_seen", "last_seen")
}

func deviceEventSchema() jsonSchema {
	return objectSchema(map[string]jsonSchema{
		"timestamp": dateTimeSchema(),
		"type":      stringSchema(string(device.EventAppeared), string(device.EventDisappeared)),
		"transport": stringSchema(),
		"endpoint":  stringSchema(),
	}, "timestamp", "type", "transport", "endpoint")
}

func connectionDecisionSchema() jsonSchema {
	return objectSchema(map[string]jsonSchema{
		"transport":   stringSchema(),
		"endpoint":    stringSchema(),
		"present":     booleanSchema(),
		"connected":   booleanSchema(),
		"policy":      stringSchema(string(connectionpolicy.PolicyAsk), string(connectionpolicy.PolicyAuto), string(connectionpolicy.PolicyDeny)),
		"action":      stringSchema(string(connectionpolicy.ActionNone), string(connectionpolicy.ActionAsk), string(connectionpolicy.ActionConnect), string(connectionpolicy.ActionDeny)),
		"reason":      stringSchema("device_not_present", "already_connected"),
		"session_id":  stringSchema(),
		"session_ref": stringSchema(),
	}, "transport", "endpoint", "present", "connected", "policy", "action")
}

func sessionSummarySchema() jsonSchema {
	return objectSchema(map[string]jsonSchema{
		"profile_origin": stringSchema(), "serial_wire": stringSchema(),
		"registration_generation": stringSchema(),
		"channel_binding":         objectSchema(map[string]jsonSchema{"id": stringSchema(), "name": stringSchema()}),
		"session_id":              stringSchema(),
		"session_ref":             stringSchema(),
		"transport":               stringSchema(),
		"endpoint":                stringSchema(),
		"label":                   stringSchema(),
		"state":                   stringSchema("open", "closing", "closed", "failed"),
		"lease":                   leaseSummarySchema(),
		"control":                 controlStatusSchema(),
	}, "session_id", "session_ref", "transport", "endpoint", "label", "state")
}

func leaseSummarySchema() jsonSchema {
	return objectSchema(map[string]jsonSchema{
		"type":        leaseTypeSchema(),
		"transfer_id": stringSchema(),
		"created_at":  dateTimeSchema(),
		"expires_at":  dateTimeSchema(),
		"state":       stringSchema("active"),
	}, "type", "created_at", "expires_at", "state")
}

func activityEventSchema() jsonSchema {
	return objectSchema(map[string]jsonSchema{
		"client":    clientIdentitySchema(),
		"timestamp": dateTimeSchema(),
		"actor":     stringSchema(string(session.ActorUser), string(session.ActorAgent), string(session.ActorSystem)),
		"operation": stringSchema(string(session.OperationWrite)),
		"data":      stringSchema(),
		"encoding":  stringSchema("base64"),
	}, "timestamp", "actor", "operation", "data", "encoding")
}

func sessionEventSchema() jsonSchema {
	return objectSchema(map[string]jsonSchema{
		"client":     clientIdentitySchema(),
		"id":         integerSchema(),
		"timestamp":  dateTimeSchema(),
		"session_id": stringSchema(),
		"type": stringSchema(
			string(session.EventSessionCreated),
			string(session.EventDebugState),
			string(session.EventDebugClientReport),
			string(session.EventSessionAttached),
			string(session.EventSessionDetached),
			string(session.EventLeaseAcquired),
			string(session.EventLeaseReleased),
			string(session.EventFileTransferStarted),
			string(session.EventFileTransferProgress),
			string(session.EventFileTransferCompleted),
			string(session.EventFileTransferCancelled),
			string(session.EventFileTransferFailed),
			string(session.EventTerminalCommandStarted),
			string(session.EventTerminalCommandOutputStarted),
			string(session.EventTerminalCommandCompleted),
			string(session.EventTerminalCommandFailed),
		),
		"actor":    stringSchema(),
		"metadata": objectSchema(nil),
	}, "id", "timestamp", "session_id", "type", "actor")
}

func cursorChunkSchema(event jsonSchema) jsonSchema {
	return objectSchema(map[string]jsonSchema{
		"events":  arraySchema(event),
		"next":    integerSchema(),
		"dropped": booleanSchema(),
	}, "events", "next", "dropped")
}

func fileTransferResultSchema() jsonSchema {
	return objectSchema(map[string]jsonSchema{
		"state":          stringSchema("completed", "cancelled", "failed"),
		"transfer_id":    stringSchema(),
		"event":          sessionEventSchema(),
		"next":           integerSchema(),
		"dropped":        booleanSchema(),
		"lease_released": booleanSchema(),
		"source_path":    stringSchema(),
		"requested_path": stringSchema(),
		"resolved_path":  stringSchema(),
		"renamed":        booleanSchema(),
		"sha256":         stringSchema(),
	}, "state", "transfer_id", "event", "next", "dropped", "lease_released")
}

func leaseSchema() jsonSchema {
	return objectSchema(map[string]jsonSchema{
		"checkpoint_target": objectSchema(map[string]jsonSchema{"registration": stringSchema(), "channel_id": stringSchema()}, "registration"),
		"control":           controlProofSchema(),
		"client":            clientIdentitySchema(),
		"session_id":        stringSchema(),
		"type":              leaseTypeSchema(),
		"transfer_id":       stringSchema(),
		"created_at":        dateTimeSchema(),
		"expires_at":        dateTimeSchema(),
		"state":             stringSchema("active"),
	}, "session_id", "type", "created_at", "expires_at", "state")
}

func leaseTypeSchema() jsonSchema {
	return stringSchema(string(app.LeaseTypeTerminal), string(app.LeaseTypeFileTransfer), string(app.LeaseTypeDebug))
}

func objectSchema(properties map[string]jsonSchema, required ...string) jsonSchema {
	return jsonSchema{Type: "object", Properties: properties, Required: required}
}

func arraySchema(items jsonSchema) jsonSchema {
	return jsonSchema{Type: "array", Items: &items}
}

func stringSchema(values ...string) jsonSchema {
	return jsonSchema{Type: "string", Enum: values}
}

func dateTimeSchema() jsonSchema {
	return jsonSchema{Type: "string", Format: "date-time"}
}

func integerSchema() jsonSchema { return jsonSchema{Type: "integer"} }

func numberSchema() jsonSchema { return jsonSchema{Type: "number"} }

func booleanSchema() jsonSchema { return jsonSchema{Type: "boolean"} }

func controlProofSchema() jsonSchema {
	return objectSchema(map[string]jsonSchema{"version": stringSchema(), "operation_id": stringSchema()}, "version")
}

func debugStatusSchema() jsonSchema {
	return objectSchema(map[string]jsonSchema{
		"debug_id": stringSchema(), "session_id": stringSchema(), "control": controlProofSchema(),
		"state":            stringSchema("starting", "stopped", "running", "exited", "recovering", "closed", "failed"),
		"recovery_failure": stringSchema(),
		"next":             integerSchema(), "expires_at": stringSchema(), "error": stringSchema(), "record_warning": stringSchema(),
	}, "debug_id", "session_id", "state", "next", "expires_at")
}

func bridgeStatusSchema() jsonSchema {
	return objectSchema(map[string]jsonSchema{
		"bridge_id": stringSchema(), "session_id": stringSchema(), "address": stringSchema(), "control": controlProofSchema(),
		"state":      stringSchema("listening", "connected", "disconnected", "recovering", "restored", "closed", "failed"),
		"expires_at": stringSchema(), "target_state": stringSchema("unverified", "shell_verified"),
		"warning": stringSchema(), "error": stringSchema(), "record_warning": stringSchema(),
	}, "bridge_id", "session_id", "state", "address", "expires_at", "target_state")
}

// clientIdentitySchema describes public provenance, never an authorization capability.
func clientIdentitySchema() jsonSchema {
	return objectSchema(map[string]jsonSchema{"client_id": stringSchema(), "name": stringSchema(), "kind": stringSchema("user", "agent", "unknown"), "instance_id": stringSchema(), "parent_instance_id": stringSchema(), "operation_id": stringSchema(), "entry": stringSchema(), "declared_entry": stringSchema()}, "client_id", "name", "kind")
}

func debugObservationSchema() jsonSchema {
	p := map[string]jsonSchema{}
	required := []string{}
	for _, key := range []string{"id", "name", "mode", "session_id", "connection", "target_state", "last_target_state", "tunnel_state", "source"} {
		p[key] = stringSchema()
		required = append(required, key)
	}
	p["client"] = clientIdentitySchema()
	p["updated_at"] = dateTimeSchema()
	p["stale"] = booleanSchema()
	p["ports"] = arraySchema(objectSchema(map[string]jsonSchema{"role": stringSchema(), "perspective": stringSchema(), "configured": stringSchema(), "address": stringSchema(), "port": integerSchema(), "state": stringSchema("observed", "unknown", "not_applicable")}, "role", "perspective", "configured", "address", "port", "state"))
	return objectSchema(p, append(required, "client", "updated_at", "stale", "ports")...)
}

func instanceUseSchema() jsonSchema {
	return objectSchema(map[string]jsonSchema{"id": stringSchema(), "session_id": stringSchema(), "kind": stringSchema("observe", "monitor", "operation"), "label": stringSchema(), "active": booleanSchema()}, "id", "session_id", "kind", "label", "active")
}
func instanceSchema() jsonSchema {
	return objectSchema(map[string]jsonSchema{"id": stringSchema(), "client": clientIdentitySchema(), "name": stringSchema(), "declared_entry": stringSchema(), "parent_instance_id": stringSchema(), "parent_operation_id": stringSchema(), "state": stringSchema("online", "expired", "ended"), "expires_at": dateTimeSchema(), "uses_truncated": booleanSchema(), "uses": arraySchema(instanceUseSchema())}, "id", "client", "name", "declared_entry", "state", "expires_at", "uses")
}

func controlStatusSchema() jsonSchema {
	return objectSchema(map[string]jsonSchema{"session_id": stringSchema(), "version": stringSchema(), "operation_id": stringSchema(), "state": stringSchema(), "client": clientIdentitySchema(), "ai_paused": booleanSchema(), "writable": booleanSchema(), "expires_at": stringSchema()}, "session_id", "version", "state", "ai_paused", "writable")
}
