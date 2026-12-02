package monitoring

import (
	"net/http"
	"sort"
)

// monitoredResource and channel descriptor families. monitoring.go's
// HandleV3 owns the routing decision since this file does not edit that
// file.

type descriptorLabel struct {
	Key         string `json:"key"`
	ValueType   string `json:"valueType"`
	Description string `json:"description"`
}

// projectIDDescription is the label description shared by every project_id label.
// projectIDLabelKey is the label key shared by every project_id label.
const (
	projectIDDescription = "The identifier of the GCP project associated with this resource, such as \"my-project\"."
	projectIDLabelKey    = "project_id"
)

type descriptor struct {
	Name        string            `json:"name,omitempty"`
	Type        string            `json:"type"`
	DisplayName string            `json:"displayName"`
	Description string            `json:"description"`
	Labels      []descriptorLabel `json:"labels"`
	LaunchStage string            `json:"launchStage"`
}

var monitoredResourceTable = []descriptor{
	{
		Type:        "cloudsql_database",
		DisplayName: "Cloud SQL Database",
		Description: "A Cloud SQL instance.",
		Labels: []descriptorLabel{
			{Key: projectIDLabelKey, ValueType: descriptorLabelStringType, Description: projectIDDescription},
			{Key: "database_id", ValueType: descriptorLabelStringType, Description: "The Google Cloud SQL instance name."},
			{Key: "region", ValueType: descriptorLabelStringType, Description: "The Google Cloud SQL region in which the database is running."},
		},
		LaunchStage: "GA",
	},
	{
		Type:        "gce_disk",
		DisplayName: "Disk",
		Description: "A disk belonging to a Compute Engine instance.",
		Labels: []descriptorLabel{
			{Key: projectIDLabelKey, ValueType: descriptorLabelStringType, Description: projectIDDescription},
			{Key: "disk_id", ValueType: descriptorLabelStringType, Description: "Unique identifier of the disk."},
			{Key: "zone", ValueType: descriptorLabelStringType, Description: "The Compute Engine zone where the disk resides."},
		},
		LaunchStage: "GA",
	},
	{
		Type:        "gce_instance",
		DisplayName: "VM Instance",
		Description: "A virtual machine instance hosted in Compute Engine.",
		Labels: []descriptorLabel{
			{Key: projectIDLabelKey, ValueType: descriptorLabelStringType, Description: projectIDDescription},
			{Key: "instance_id", ValueType: descriptorLabelStringType, Description: "The numeric VM instance identifier assigned by Compute Engine."},
			{Key: "zone", ValueType: descriptorLabelStringType, Description: "The Compute Engine zone in which the VM is running."},
		},
		LaunchStage: "GA",
	},
	{
		Type:        "gcs_bucket",
		DisplayName: "GCS Bucket",
		Description: "A Google Cloud Storage (GCS) bucket.",
		Labels: []descriptorLabel{
			{Key: projectIDLabelKey, ValueType: descriptorLabelStringType, Description: projectIDDescription},
			{Key: "bucket_name", ValueType: descriptorLabelStringType, Description: "An immutable name of the bucket."},
			{Key: "location", ValueType: descriptorLabelStringType, Description: "Location of the bucket."},
		},
		LaunchStage: "GA",
	},
	{
		Type:        "global",
		DisplayName: "Global",
		Description: "A resource type that is not associated with any specific resource.",
		Labels: []descriptorLabel{
			{Key: projectIDLabelKey, ValueType: descriptorLabelStringType, Description: projectIDDescription},
		},
		LaunchStage: "GA",
	},
	{
		Type:        "k8s_cluster",
		DisplayName: "Kubernetes Cluster",
		Description: "A Kubernetes cluster. It contains Kubernetes audit logs from the cluster.",
		Labels: []descriptorLabel{
			{Key: projectIDLabelKey, ValueType: descriptorLabelStringType, Description: projectIDDescription},
			{Key: "location", ValueType: descriptorLabelStringType, Description: "The physical location of the cluster."},
			{Key: "cluster_name", ValueType: descriptorLabelStringType, Description: "The name of the cluster."},
		},
		LaunchStage: "GA",
	},
	{
		Type:        "pubsub_subscription",
		DisplayName: "Cloud Pub/Sub Subscription",
		Description: "A subscription in Google Cloud Pub/Sub.",
		Labels: []descriptorLabel{
			{Key: projectIDLabelKey, ValueType: descriptorLabelStringType, Description: projectIDDescription},
			{Key: "subscription_id", ValueType: descriptorLabelStringType, Description: "The identifier of the subscription, such as \"my-subscription\"."},
		},
		LaunchStage: "GA",
	},
	{
		Type:        "pubsub_topic",
		DisplayName: "Cloud Pub/Sub Topic",
		Description: "A topic in Google Cloud Pub/Sub.",
		Labels: []descriptorLabel{
			{Key: projectIDLabelKey, ValueType: descriptorLabelStringType, Description: projectIDDescription},
			{Key: "topic_id", ValueType: descriptorLabelStringType, Description: "The identifier of the topic, such as \"my-topic\"."},
		},
		LaunchStage: "GA",
	},
}

var notificationChannelTable = []descriptor{
	{
		Type:        "campfire",
		DisplayName: "Campfire",
		Description: "A channel that sends notifications to a Campfire room.",
		Labels: []descriptorLabel{
			{Key: "room_name", ValueType: descriptorLabelStringType, Description: "The Campfire room to which to post notifications."},
		},
		LaunchStage: "DEPRECATED",
	},
	{
		Type:        "email",
		DisplayName: "Email",
		Description: "A channel that sends notifications via email.",
		Labels: []descriptorLabel{
			{Key: "email_address", ValueType: descriptorLabelStringType, Description: "An address to send email."},
		},
		LaunchStage: "GA",
	},
	{
		Type:        "google_chat",
		DisplayName: "Google Chat",
		Description: "A channel that sends notifications to a Google Chat space.",
		Labels: []descriptorLabel{
			{Key: "webhook_url", ValueType: descriptorLabelStringType, Description: "The URL of the Google Chat webhook."},
		},
		LaunchStage: "GA",
	},
	{
		Type:        "hipchat",
		DisplayName: "HipChat",
		Description: "A channel that sends notifications to a HipChat room.",
		Labels: []descriptorLabel{
			{Key: "room_id", ValueType: descriptorLabelStringType, Description: "The ID of the HipChat room to which to post notifications."},
		},
		LaunchStage: "DEPRECATED",
	},
	{
		Type:        "pagerduty",
		DisplayName: "PagerDuty",
		Description: "A channel that sends notifications to PagerDuty.",
		Labels: []descriptorLabel{
			{Key: "service_key", ValueType: descriptorLabelStringType, Description: "The service key provided by PagerDuty. This field is obfuscated when the channel is fetched."},
		},
		LaunchStage: "GA",
	},
	{
		Type:        "pubsub",
		DisplayName: "Pub/Sub",
		Description: "A channel that sends notifications to a Pub/Sub topic.",
		Labels: []descriptorLabel{
			{Key: "topic", ValueType: descriptorLabelStringType, Description: "The Pub/Sub topic to send notifications to."},
		},
		LaunchStage: "GA",
	},
	{
		Type:        "slack",
		DisplayName: "Slack",
		Description: "A channel that sends notifications to Slack.",
		Labels: []descriptorLabel{
			{Key: "auth_token", ValueType: descriptorLabelStringType, Description: "A permanent authentication token provided by Slack. This field is obfuscated by returning only a few characters of the key when fetched."},
			{Key: "channel_name", ValueType: descriptorLabelStringType, Description: "The Slack channel to which to post notifications."},
		},
		LaunchStage: "GA",
	},
	{
		Type:        "sms",
		DisplayName: "SMS",
		Description: "A channel that sends notifications via SMS.",
		Labels: []descriptorLabel{
			{Key: "number", ValueType: descriptorLabelStringType, Description: "The phone number to send notifications to."},
		},
		LaunchStage: "GA",
	},
	{
		Type:        "webhook_basicauth",
		DisplayName: "Webhook Basic Auth",
		Description: "A channel that sends notifications to a webhook URL using HTTP basic authentication.",
		Labels: []descriptorLabel{
			{Key: "password", ValueType: descriptorLabelStringType, Description: "The password. The field is obfuscated when the channel is fetched."},
			{Key: "url", ValueType: descriptorLabelStringType, Description: "The public URL to which to publish the webhook."},
			{Key: "username", ValueType: descriptorLabelStringType, Description: "The username."},
		},
		LaunchStage: "GA",
	},
	{
		Type:        "webhook_tokenauth",
		DisplayName: "Webhook Token Auth",
		Description: "A channel that sends notifications to a webhook URL using a shared token in the URL.",
		Labels: []descriptorLabel{
			{Key: "url", ValueType: descriptorLabelStringType, Description: "The public URL to which to publish the webhook."},
		},
		LaunchStage: "GA",
	},
}

type descriptorFamily struct {
	pathSegment string
	responseKey string
	notFoundMsg string
	table       []descriptor
}

var descriptorFamilies = map[string]descriptorFamily{
	famResourceDescriptors: {
		pathSegment: famResourceDescriptors,
		responseKey: "resourceDescriptors",
		notFoundMsg: "monitored resource descriptor not found",
		table:       monitoredResourceTable,
	},
	famChannelDescriptors: {
		pathSegment: famChannelDescriptors,
		responseKey: "channelDescriptors",
		notFoundMsg: "notification channel descriptor not found",
		table:       notificationChannelTable,
	},
}

func init() {
	sort.Slice(monitoredResourceTable, func(i, j int) bool { return monitoredResourceTable[i].Type < monitoredResourceTable[j].Type })
	sort.Slice(notificationChannelTable, func(i, j int) bool { return notificationChannelTable[i].Type < notificationChannelTable[j].Type })
}

// HandleDescriptors routes both descriptor families. monitoring.go's
// HandleV3 owns the routing decision, so this returns false when the path is
// not a descriptor path.
func (s *Service) HandleDescriptors(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) < 3 || parts[0] != segmentProjects {
		return false
	}
	family, ok := descriptorFamilies[parts[2]]
	if !ok {
		return false
	}
	project := parts[1]
	rest := parts[3:]

	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, statusMethodNotAllowed, "method not allowed")
		return true
	}
	if len(rest) == 0 {
		out := make([]descriptor, 0, len(family.table))
		for _, d := range family.table {
			d.Name = segmentProjects + "/" + project + "/" + family.pathSegment + "/" + d.Type
			out = append(out, d)
		}
		writeJSON(w, http.StatusOK, map[string]any{family.responseKey: out})
		return true
	}
	if len(rest) == 1 {
		for _, d := range family.table {
			if d.Type == rest[0] {
				d.Name = segmentProjects + "/" + project + "/" + family.pathSegment + "/" + d.Type
				writeJSON(w, http.StatusOK, d)
				return true
			}
		}
	}
	writeErr(w, http.StatusNotFound, statusNotFound, family.notFoundMsg)
	return true
}
