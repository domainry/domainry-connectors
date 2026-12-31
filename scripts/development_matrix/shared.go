package main

import (
	mcptool "github.com/domainry/domainry-connector-sdk/mcptool"
	analytics_warehouse_bigquery "github.com/domainry/domainry-connectors/providers/analytics_warehouse/bigquery"
	analytics_warehouse_snowflake "github.com/domainry/domainry-connectors/providers/analytics_warehouse/snowflake"
	external_database_bigquery "github.com/domainry/domainry-connectors/providers/external_database/bigquery"
	external_database_mysql "github.com/domainry/domainry-connectors/providers/external_database/mysql"
	external_database_postgres "github.com/domainry/domainry-connectors/providers/external_database/postgres"
	external_database_snowflake "github.com/domainry/domainry-connectors/providers/external_database/snowflake"
	external_database_sqlserver "github.com/domainry/domainry-connectors/providers/external_database/sqlserver"
	google_workspace_google "github.com/domainry/domainry-connectors/providers/google_workspace/google"
	knowledge_base_http_api "github.com/domainry/domainry-connectors/providers/knowledge_base/http_api"
	lms_moodle "github.com/domainry/domainry-connectors/providers/lms/moodle"
	lms_talentlms "github.com/domainry/domainry-connectors/providers/lms/talentlms"
	microsoft_365_microsoft "github.com/domainry/domainry-connectors/providers/microsoft_365/microsoft"
	sso_oidc "github.com/domainry/domainry-connectors/providers/sso/oidc"

	"reflect"
	"strings"

	cal "github.com/domainry/domainry-connector-sdk/calendar"
	cw "github.com/domainry/domainry-connector-sdk/calendarwrite"
	collab "github.com/domainry/domainry-connector-sdk/collaborationwrite"
	mail "github.com/domainry/domainry-connector-sdk/mail"
	attachment "github.com/domainry/domainry-connector-sdk/mailattachment"
	mw "github.com/domainry/domainry-connector-sdk/mailwrite"
	feishu "github.com/domainry/domainry-connectors/providers/appointment_scheduling/feishu_calendar"
	"github.com/domainry/domainry-connectors/providers/email/ses"
	"github.com/domainry/domainry-connectors/providers/email/smtp"
)

// Shared SDK operations are not necessarily part of a connector's product
// definition. Reflect the wire DTO rather than maintaining another field list.
func sharedInput(pair, op string) any {
	switch pair + "/" + op {
	case "google_workspace/google/gmail_get_message":
		return google_workspace_google.GmailGetMessageInput{}
	case "google_workspace/google/gmail_list_messages":
		return google_workspace_google.GmailListMessagesInput{}
	case "google_workspace/google/gmail_watch":
		return google_workspace_google.GmailWatchInput{}
	case "google_workspace/google/sync_calendar":
		return google_workspace_google.SyncCalendarInput{}
	case "google_workspace/google/sync_drive_file_refs":
		return google_workspace_google.SyncDriveFileRefsInput{}
	case "google_workspace/google/sync_email_history":
		return google_workspace_google.SyncEmailHistoryInput{}
	case "microsoft_365/microsoft/sync_calendar":
		return microsoft_365_microsoft.SyncInput{}
	case "microsoft_365/microsoft/sync_contacts":
		return microsoft_365_microsoft.SyncInput{}
	case "microsoft_365/microsoft/sync_one_drive_file_refs":
		return microsoft_365_microsoft.SyncInput{}
	case "microsoft_365/microsoft/sync_outlook_mail":
		return microsoft_365_microsoft.SyncInput{}
	case "knowledge_base/http_api/analysis_table_catalog":
		return knowledge_base_http_api.AnalysisTableCatalogInput{}
	case "sso/oidc/list_users":
		return sso_oidc.ListUsersInput{}
	case "analytics_warehouse/bigquery/list_tables":
		return analytics_warehouse_bigquery.ListTablesInput{}
	case "analytics_warehouse/bigquery/sample_query":
		return analytics_warehouse_bigquery.SampleQueryInput{}
	case "analytics_warehouse/snowflake/list_tables":
		return analytics_warehouse_snowflake.ListTablesInput{}
	case "analytics_warehouse/snowflake/sample_query":
		return analytics_warehouse_snowflake.SampleQueryInput{}
	case "external_database/bigquery/list_tables":
		return external_database_bigquery.ListTablesInput{}
	case "external_database/bigquery/sample_query":
		return external_database_bigquery.SampleQueryInput{}
	case "external_database/snowflake/list_tables":
		return external_database_snowflake.ListTablesInput{}
	case "external_database/snowflake/sample_query":
		return external_database_snowflake.SampleQueryInput{}
	case "external_database/mysql/list_tables":
		return external_database_mysql.ListTablesInput{}
	case "external_database/mysql/sample_query":
		return external_database_mysql.SampleQueryInput{}
	case "external_database/postgres/list_tables":
		return external_database_postgres.ListTablesInput{}
	case "external_database/postgres/sample_query":
		return external_database_postgres.SampleQueryInput{}
	case "external_database/sqlserver/list_tables":
		return external_database_sqlserver.ListTablesInput{}
	case "external_database/sqlserver/sample_query":
		return external_database_sqlserver.SampleQueryInput{}
	case "lms/talentlms/list_courses":
		return lms_talentlms.ListCoursesInput{}
	case "lms/moodle/list_courses":
		return lms_moodle.ListCoursesInput{}
	case "mcp_tool/mcp/list_tools":
		return mcptool.ListToolsRequest{}
	}
	if op == "send_security_email" {
		switch pair {
		case "email/ses":
			return ses.SendEmailInput{}
		case "email/smtp":
			return smtp.SendEmailInput{}
		}
	}
	switch op {
	case "calendar_list":
		return cal.PageRequest{}
	case "calendar_event":
		return cal.EventRequest{}
	case "calendar_events":
		return cal.EventsRequest{}
	case "calendar_availability":
		return cal.AvailabilityRequest{}
	case "calendar_event_create":
		return cw.CreateRequest{}
	case "calendar_event_inspect":
		return cw.InspectRequest{}
	case "calendar_event_update":
		return cw.UpdateRequest{}
	case "fetch_meeting_content":
		return feishu.FetchMeetingContentInput{}
	case "mail_list":
		return mail.PageRequest{}
	case "mail_read":
		return mail.ReadRequest{}
	case "mail_search":
		return mail.SearchRequest{}
	case "mail_reply":
		return mw.ReplyRequest{}
	case "mail_send":
		return mw.SendRequest{}
	case "mail_attachment_download":
		return attachment.DownloadRequest{}
	case "collaboration_message_send":
		return collab.SendRequest{}
	}
	return nil
}
func dtoParameters(t reflect.Type) []parameter {
	var out []parameter
	for _, field := range reflect.VisibleFields(t) {
		key, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if key == "" || key == "-" || !field.IsExported() {
			continue
		}
		out = append(out, parameter{Key: key, Type: field.Type.String()})
	}
	return out
}
