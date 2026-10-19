package uptime

import (
	"encoding/json"
	"fmt"
	"net/mail"
	"net/url"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"wemanageit/internal/kuma"
)

// Notifications: Kuma's providers map to Alerter kinds (see Appendix A of
// docs/design/status-monitoring.md). Each provider names its Kuma type,
// the Alerter kind and the fields as pairs of Kuma key and Alerter key.
// Built-in kinds (slack, discord, telegram, ntfy, gotify, apprise, email,
// webhook) keep their settings in the destination itself, under the keys
// below; every other kind keeps them in destination.fields.

type kumaProvider struct {
	Kuma   string
	Kind   string
	Fields [][2]string
}

var kumaProviders = []kumaProvider{
	// Built-in Alerter kinds.
	{"discord", "discord", [][2]string{{"discordWebhookUrl", "url"}}},
	{"slack", "slack", [][2]string{{"slackwebhookURL", "url"}}},
	{"mattermost", "slack", [][2]string{{"mattermostWebhookUrl", "url"}}},
	{"telegram", "telegram", [][2]string{{"telegramBotToken", "token"}, {"telegramChatID", "chatId"}}},
	{"ntfy", "ntfy", nil},
	{"gotify", "gotify", [][2]string{{"gotifyserverurl", "url"}, {"gotifyapplicationToken", "token"}}},
	{"apprise", "apprise", [][2]string{{"appriseURL", "targets"}}},
	{"smtp", "email", [][2]string{{"smtpHost", "host"}, {"smtpUsername", "username"}, {"smtpPassword", "password"}, {"smtpFrom", "from"}}},
	{"webhook", "webhook", [][2]string{{"webhookURL", "url"}}},
	// Native kinds.
	{"teams", "teams", [][2]string{{"webhookUrl", "webhookUrl"}}},
	{"GoogleChat", "googlechat", [][2]string{{"googleChatWebhookURL", "webhookUrl"}}},
	{"matrix", "matrix", [][2]string{{"homeserverUrl", "homeserverUrl"}, {"accessToken", "accessToken"}, {"internalRoomId", "roomId"}}},
	{"rocket.chat", "rocketchat", [][2]string{{"rocketwebhookURL", "webhookUrl"}, {"rocketchannel", "channel"}, {"rocketusername", "username"}}},
	{"NextcloudTalk", "nextcloudtalk", [][2]string{{"nextcloudtalkServerUrl", "serverUrl"}, {"nextcloudtalkConversationToken", "conversationToken"}, {"nextcloudtalkBotSecret", "botSecret"}}},
	{"pumble", "pumble", [][2]string{{"webhookURL", "webhookUrl"}}},
	{"ZohoCliq", "zohocliq", [][2]string{{"webhookUrl", "webhookUrl"}}},
	{"Feishu", "feishu", [][2]string{{"feishuWebHookUrl", "webhookUrl"}}},
	{"DingDing", "dingtalk", [][2]string{{"webHookUrl", "webhookUrl"}, {"secretKey", "signingSecret"}}},
	{"WeCom", "wecom", nil},
	{"line", "line", [][2]string{{"lineChannelAccessToken", "accessToken"}, {"lineUserID", "to"}}},
	{"threema", "threema", [][2]string{{"threemaSenderIdentity", "gatewayId"}, {"threemaSecret", "apiSecret"}, {"threemaRecipient", "recipient"}}},
	{"signal", "signal", [][2]string{{"signalURL", "apiUrl"}, {"signalNumber", "number"}, {"signalRecipients", "recipients"}}},
	{"Kook", "kook", [][2]string{{"kookBotToken", "botToken"}, {"kookGuildID", "channelId"}}},
	{"bale", "bale", [][2]string{{"baleBotToken", "botToken"}, {"baleChatID", "chatId"}}},
	{"stackfield", "stackfield", [][2]string{{"stackfieldwebhookURL", "webhookUrl"}}},
	{"PagerDuty", "pagerduty", [][2]string{{"pagerdutyIntegrationKey", "routingKey"}}},
	{"Opsgenie", "opsgenie", [][2]string{{"opsgenieApiKey", "apiKey"}, {"opsgenieRegion", "region"}}},
	{"JiraServiceManagement", "jiraservicemanagement", [][2]string{{"jsmApiKey", "apiKey"}, {"jsmApiUrl", "apiUrl"}}},
	{"Splunk", "splunkoncall", [][2]string{{"splunkRestURL", "url"}, {"splunkRoutingKey", "routingKey"}}},
	{"squadcast", "squadcast", [][2]string{{"squadcastWebhookURL", "url"}}},
	{"GoAlert", "goalert", nil},
	{"GrafanaOncall", "grafanaoncall", [][2]string{{"GrafanaOncallURL", "url"}}},
	{"alerta", "alerta", [][2]string{{"alertaApiEndpoint", "url"}, {"alertaApiKey", "apiKey"}, {"alertaEnvironment", "environment"}}},
	{"SIGNL4", "signl4", [][2]string{{"webhookURL", "url"}}},
	{"Keep", "keep", [][2]string{{"webhookURL", "url"}, {"webhookAPIKey", "apiKey"}}},
	{"ClickUp", "clickup", [][2]string{{"clickupToken", "token"}, {"clickupListId", "listId"}}},
	{"HomeAssistant", "homeassistant", [][2]string{{"homeAssistantUrl", "url"}, {"longLivedAccessToken", "token"}, {"notificationService", "service"}}},
	{"pushover", "pushover", [][2]string{{"pushoverapptoken", "appToken"}, {"pushoveruserkey", "userKey"}, {"pushoverdevice", "device"}, {"pushoversounds", "sound"}}},
	{"pushbullet", "pushbullet", [][2]string{{"pushbulletAccessToken", "token"}}},
	{"Bark", "bark", [][2]string{{"barkGroup", "group"}}},
	{"gorush", "gorush", [][2]string{{"gorushServerURL", "url"}, {"gorushPlatform", "platform"}, {"gorushDeviceToken", "tokens"}, {"gorushTopic", "topic"}}},
	{"twilio", "twilio", [][2]string{{"twilioAccountSID", "accountSid"}, {"twilioAuthToken", "authToken"}, {"twilioFromNumber", "from"}, {"twilioToNumber", "to"}}},
	{"SendGrid", "sendgrid", [][2]string{{"sendgridApiKey", "apiKey"}, {"sendgridFromEmail", "from"}, {"sendgridToEmail", "to"}}},
	{"Resend", "resend", [][2]string{{"resendApiKey", "apiKey"}, {"resendFromEmail", "from"}, {"resendToEmail", "to"}}},
	{"Brevo", "brevo", [][2]string{{"brevoApiKey", "apiKey"}, {"brevoFromEmail", "from"}, {"brevoFromName", "fromName"}, {"brevoToEmail", "to"}}},
	{"AliyunSMS", "aliyun-sms", [][2]string{{"accessKeyId", "accessKeyId"}, {"secretAccessKey", "accessKeySecret"}, {"phonenumber", "phoneNumbers"}, {"signName", "signName"}, {"templateCode", "templateCode"}}},
	{"Teltonika", "teltonika", [][2]string{{"teltonikaUrl", "url"}, {"teltonikaUsername", "username"}, {"teltonikaPassword", "password"}, {"teltonikaModem", "modem"}, {"teltonikaPhoneNumber", "phoneNumber"}}},
	// Template webhook presets.
	{"Whatsapp360messenger", "360messenger", [][2]string{{"Whatsapp360messengerAuthToken", "apiKey"}, {"Whatsapp360messengerRecipient", "recipient"}}},
	{"Elks", "46elks", [][2]string{{"elksUsername", "username"}, {"elksAuthToken", "password"}, {"elksFromNumber", "from"}, {"elksToNumber", "to"}}},
	{"AlertNow", "alertnow", [][2]string{{"alertNowWebhookURL", "webhookUrl"}}},
	{"amootsms", "amootsms", [][2]string{{"amootApiToken", "apiToken"}, {"amootLineNumber", "lineNumber"}, {"amootMobiles", "mobiles"}}},
	{"bearsms", "bearsms", [][2]string{{"bearsmsUsername", "username"}, {"bearsmsHashKey", "hashKey"}, {"bearsmsPhoneNumber", "phoneNumber"}, {"bearsmsSenderId", "senderId"}}},
	{"Bitrix24", "bitrix24", [][2]string{{"bitrix24WebhookURL", "webhookUrl"}, {"bitrix24UserID", "userId"}}},
	{"CallMeBot", "callmebot", nil},
	{"Cellsynt", "cellsynt", [][2]string{{"cellsyntLogin", "username"}, {"cellsyntPassword", "password"}, {"cellsyntDestination", "destination"}, {"cellsyntOriginatortype", "originatorType"}, {"cellsyntOriginator", "originator"}, {"cellsyntAllowLongSMS", "longSms"}}},
	{"clicksendsms", "clicksendsms", [][2]string{{"clicksendsmsLogin", "username"}, {"clicksendsmsPassword", "apiKey"}, {"clicksendsmsToNumber", "to"}, {"clicksendsmsSenderName", "from"}}},
	{"egosms", "egosms", [][2]string{{"egosmsUsername", "username"}, {"egosmsPassword", "password"}, {"egosmsPhoneNumber", "phoneNumber"}, {"egosmsSender", "sender"}}},
	{"evolution", "evolution", [][2]string{{"evolutionApiUrl", "apiUrl"}, {"evolutionInstanceName", "instance"}, {"evolutionAuthToken", "apiKey"}, {"evolutionRecipient", "recipient"}}},
	{"FlashDuty", "flashduty", [][2]string{{"flashdutyIntegrationKey", "integrationKey"}}},
	{"Flowtriq", "flowtriq", [][2]string{{"flowtriqWebhookUrl", "webhookUrl"}, {"flowtriqApiKey", "apiKey"}}},
	{"fluxer", "fluxer", [][2]string{{"fluxerWebhookUrl", "webhookUrl"}, {"fluxerUsername", "username"}}},
	{"FreeMobile", "freemobile", [][2]string{{"freemobileUser", "user"}, {"freemobilePass", "pass"}}},
	{"GoogleSheets", "google-sheets", [][2]string{{"googleSheetsWebhookUrl", "webAppUrl"}}},
	{"gtxmessaging", "gtx-messaging", [][2]string{{"gtxMessagingApiKey", "apiKey"}, {"gtxMessagingFrom", "from"}, {"gtxMessagingTo", "to"}}},
	{"HaloPSA", "halopsa", [][2]string{{"halowebhookurl", "webhookUrl"}, {"haloUsername", "username"}, {"haloPassword", "password"}}},
	{"HeiiOnCall", "heii-oncall", [][2]string{{"heiiOnCallApiKey", "apiKey"}, {"heiiOnCallTriggerId", "triggerId"}}},
	{"Indigo", "indigo", [][2]string{{"indigoUrl", "url"}, {"indigoApiKey", "apiKey"}, {"indigoVariableId", "objectId"}}},
	{"lunasea", "lunasea", [][2]string{{"lunaseaTarget", "target"}}},
	{"max", "max", [][2]string{{"maxApiUrl", "apiUrl"}, {"maxBotToken", "botToken"}, {"maxChatID", "chatId"}}},
	{"Milky", "milky", [][2]string{{"httpAddr", "url"}, {"accessToken", "accessToken"}, {"msgType", "messageType"}, {"recieverId", "receiverId"}}},
	{"notifery", "notifery", [][2]string{{"notiferyApiKey", "apiKey"}, {"notiferyGroup", "group"}}},
	{"notifyapp", "notifyapp", [][2]string{{"notifyAppDeviceId", "deviceId"}, {"notifyAppToken", "token"}, {"notifyAppIconUrl", "iconUrl"}}},
	{"octopush", "octopush", [][2]string{{"octopushLogin", "apiLogin"}, {"octopushAPIKey", "apiKey"}, {"octopushPhoneNumber", "phoneNumber"}, {"octopushSMSType", "smsType"}, {"octopushSenderName", "sender"}}},
	{"OneBot", "onebot", [][2]string{{"httpAddr", "url"}, {"accessToken", "accessToken"}, {"msgType", "messageType"}, {"recieverId", "receiverId"}}},
	{"OneChat", "onechat", [][2]string{{"accessToken", "accessToken"}, {"botId", "botId"}, {"recieverId", "receiverId"}}},
	{"Onesender", "onesender", [][2]string{{"onesenderURL", "url"}, {"onesenderToken", "token"}, {"onesenderTypeReceiver", "receiverType"}, {"onesenderReceiver", "receiver"}}},
	{"Ooredoo", "ooredoo", [][2]string{{"ooredooServerUrl", "serverUrl"}, {"ooredooBearerToken", "bearerToken"}, {"ooredooUsername", "username"}, {"ooredooAccessKey", "accessKey"}, {"ooredooToNumber", "to"}}},
	{"openwa", "openwa", [][2]string{{"openwaApiUrl", "apiUrl"}, {"openwaApiKey", "apiKey"}, {"openwaSession", "session"}, {"openwaChatId", "chatId"}}},
	{"PagerTree", "pagertree", [][2]string{{"pagertreeIntegrationUrl", "integrationUrl"}, {"pagertreeUrgency", "urgency"}}},
	{"pinglet", "pinglet", [][2]string{{"pingletPublishUrl", "publishUrl"}, {"pingletApiKey", "apiKey"}}},
	{"plivo", "plivo", [][2]string{{"plivoAuthID", "authId"}, {"plivoAuthToken", "authToken"}, {"plivoFromNumber", "from"}, {"plivoToNumber", "to"}}},
	{"promosms", "promosms", [][2]string{{"promosmsLogin", "login"}, {"promosmsPassword", "password"}, {"promosmsPhoneNumber", "phoneNumber"}, {"promosmsSMSType", "smsType"}, {"promosmsSenderName", "sender"}, {"promosmsAllowLongSMS", "longSms"}}},
	{"PushDeer", "pushdeer", [][2]string{{"pushdeerServer", "server"}, {"pushdeerKey", "pushKey"}}},
	{"PushPlus", "pushplus", [][2]string{{"pushPlusSendKey", "token"}}},
	{"pushy", "pushy", [][2]string{{"pushyAPIKey", "apiKey"}, {"pushyToken", "deviceToken"}}},
	{"ServerChan", "serverchan", [][2]string{{"serverChanSendKey", "sendKey"}}},
	{"serwersms", "serwersms", [][2]string{{"serwersmsUsername", "username"}, {"serwersmsPassword", "password"}, {"serwersmsPhoneNumber", "recipient"}, {"serwersmsSenderName", "sender"}}},
	{"SevenIO", "sevenio", [][2]string{{"sevenioApiKey", "apiKey"}, {"sevenioReceiver", "to"}, {"sevenioSender", "from"}}},
	{"signalgrid", "signalgrid", [][2]string{{"signalgridClientKey", "clientKey"}, {"signalgridChannel", "channel"}}},
	{"SMSGateway", "sms-gateway", [][2]string{{"smsgatewayUrl", "url"}, {"smsgatewayApiKey", "apiKey"}, {"smsgatewayTo", "to"}}},
	{"SMSPlanet", "sms-planet", [][2]string{{"smsplanetApiToken", "apiToken"}, {"smsplanetSenderName", "from"}, {"smsplanetPhoneNumbers", "to"}}},
	{"smsc", "smsc", [][2]string{{"smscLogin", "login"}, {"smscPassword", "password"}, {"smscToNumber", "phones"}, {"smscSenderName", "sender"}, {"smscTranslit", "translit"}}},
	{"SMSEagle", "smseagle", [][2]string{{"smseagleUrl", "url"}, {"smseagleToken", "token"}, {"smseagleRecipientTo", "to"}, {"smseagleRecipientContact", "contacts"}, {"smseagleRecipientGroup", "groups"}, {"smseaglePriority", "priority"}}},
	{"smsir", "smsir", [][2]string{{"smsirApiKey", "apiKey"}, {"smsirNumber", "mobile"}, {"smsirTemplate", "templateId"}}},
	{"SMSManager", "smsmanager", [][2]string{{"smsmanagerApiKey", "apiKey"}, {"numbers", "number"}, {"messageType", "gateway"}}},
	{"SMSPartner", "smspartner", [][2]string{{"smspartnerApikey", "apiKey"}, {"smspartnerPhoneNumber", "phoneNumbers"}, {"smspartnerSenderName", "sender"}}},
	{"SpugPush", "spugpush", [][2]string{{"templateKey", "templateKey"}}},
	{"PushByTechulus", "techulus-push", [][2]string{{"pushAPIKey", "apiKey"}, {"pushChannel", "channel"}, {"pushSound", "sound"}, {"pushTimeSensitive", "timeSensitive"}}},
	{"telnyx", "telnyx", [][2]string{{"telnyxApiKey", "apiKey"}, {"telnyxPhoneNumber", "from"}, {"telnyxToNumber", "to"}, {"telnyxMessagingProfileId", "profileId"}}},
	{"TurboSMTP", "turbosmtp", [][2]string{{"turbosmtpRegion", "region"}, {"turbosmtpConsumerKey", "consumerKey"}, {"turbosmtpConsumerSecret", "consumerSecret"}, {"turbosmtpFromEmail", "from"}, {"turbosmtpToEmail", "to"}, {"turbosmtpCcEmail", "cc"}, {"turbosmtpBccEmail", "bcc"}, {"turbosmtpSubject", "subject"}}},
	{"VK", "vk", [][2]string{{"vkAccessToken", "accessToken"}, {"vkPeerId", "peerId"}, {"vkApiVersion", "apiVersion"}, {"vkDontParseLinks", "dontParseLinks"}}},
	{"VKTeams", "vkteams", [][2]string{{"vkteamsBaseUrl", "baseUrl"}, {"vkteamsBotToken", "botToken"}, {"vkteamsChatId", "chatId"}}},
	{"waha", "waha", [][2]string{{"wahaApiUrl", "apiUrl"}, {"wahaApiKey", "apiKey"}, {"wahaSession", "session"}, {"wahaChatId", "chatId"}}},
	{"whapi", "whapi", [][2]string{{"whapiApiUrl", "apiUrl"}, {"whapiAuthToken", "token"}, {"whapiRecipient", "recipient"}}},
	{"WPush", "wpush", [][2]string{{"wpushAPIkey", "apiKey"}, {"wpushChannel", "channel"}}},
	{"WxPusher", "wxpusher", [][2]string{{"wxpusherSPT", "spt"}}},
	{"YZJ", "yzj", [][2]string{{"yzjWebHookUrl", "webhookUrl"}, {"yzjToken", "token"}}},
}

// kumaApprise are Kuma providers with no Alerter kind that Apprise reaches
// (Appendix A, "A"): the import asks for the Apprise URL by hand.
var kumaApprise = map[string]string{"nostr": "nostr://", "linenotify": "line://"}

func findProvider(kumaType string) (kumaProvider, bool) {
	n := strings.ToLower(strings.NewReplacer("_", "", "-", "", ".", "", " ", "").Replace(kumaType))
	for _, p := range kumaProviders {
		if strings.ToLower(strings.NewReplacer(".", "").Replace(p.Kuma)) == n {
			return p, true
		}
	}
	return kumaProvider{}, false
}

func providerForKind(kind string) (kumaProvider, bool) {
	for _, p := range kumaProviders {
		if p.Kind == kind && p.Kuma != "mattermost" {
			return p, true
		}
	}
	return kumaProvider{}, false
}

// alertKind is an Alerter kind as GET /api/alerters/kinds describes it.
type alertKind struct {
	Name    string           `json:"name"`
	Label   string           `json:"label"`
	Builtin bool             `json:"builtin"`
	Preset  bool             `json:"preset"`
	Fields  []alertKindField `json:"fields"`
}

type alertKindField struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Type     string   `json:"type"`
	Required bool     `json:"required"`
	Options  []string `json:"options"`
	Default  string   `json:"default"`
}

// builtinAlerterKinds keep their settings outside fields.
var builtinAlerterKinds = []string{"slack", "discord", "telegram", "ntfy", "gotify", "apprise", "email", "webhook"}

// builtinSecrets are the write-only settings of built-in kinds.
var builtinSecrets = map[string][]string{"slack": {"url", "targets"}, "discord": {"url", "targets"}, "apprise": {"url", "targets"},
	"webhook": {"url", "secret", "headers"}, "telegram": {"token"}, "ntfy": {"token", "password"}, "gotify": {"token", "password"}, "email": {"password"}}

// alerterDest mirrors alerts.Destination.
type alerterDest struct {
	URL      string            `json:"url,omitempty"`
	Token    string            `json:"token,omitempty"`
	ChatID   string            `json:"chatId,omitempty"`
	Secret   string            `json:"secret,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	Targets  string            `json:"targets,omitempty"`
	Host     string            `json:"host,omitempty"`
	Port     int               `json:"port,omitempty"`
	Security string            `json:"security,omitempty"`
	Username string            `json:"username,omitempty"`
	Password string            `json:"password,omitempty"`
	From     string            `json:"from,omitempty"`
	To       []string          `json:"to,omitempty"`
	Fields   map[string]string `json:"fields,omitempty"`
}

func (d *alerterDest) set(key, v string) {
	switch key {
	case "url":
		d.URL = v
	case "token":
		d.Token = v
	case "chatId":
		d.ChatID = v
	case "secret":
		d.Secret = v
	case "targets":
		d.Targets = v
	case "host":
		d.Host = v
	case "security":
		d.Security = v
	case "username":
		d.Username = v
	case "password":
		d.Password = v
	case "from":
		d.From = v
	}
}

func (d alerterDest) get(key string) string {
	switch key {
	case "url":
		return d.URL
	case "token":
		return d.Token
	case "chatId":
		return d.ChatID
	case "secret":
		return d.Secret
	case "targets":
		return d.Targets
	case "host":
		return d.Host
	case "security":
		return d.Security
	case "username":
		return d.Username
	case "password":
		return d.Password
	case "from":
		return d.From
	}
	return ""
}

// alerterDraft is an Alerter to create (the body of POST /api/alerters).
type alerterDraft struct {
	Name          string      `json:"name"`
	Kind          string      `json:"kind"`
	Enabled       bool        `json:"enabled"`
	Destination   alerterDest `json:"destination"`
	Types         []string    `json:"types"`
	MinLevel      string      `json:"minLevel"`
	SendResolved  bool        `json:"sendResolved"`
	UptimeDefault bool        `json:"uptimeDefault"`
	Version       int         `json:"version,omitempty"`
}

// mapKumaNotification maps a Kuma notification to an Alerter. kinds are
// the Alerter kinds this Core offers; appriseURL is the Apprise API
// address chosen on the import, if any.
func mapKumaNotification(o kuma.Object, kinds map[string]alertKind, appriseURL string) (alerterDraft, []string, []string) {
	notes, reasons := []string{}, []string{}
	name := strings.TrimSpace(o.Str("name"))
	if name == "" {
		name = "Kuma notification " + o.ID()
	}
	if utf8.RuneCountInString(name) > 80 {
		name = string([]rune(name)[:80])
		notes = append(notes, "The name was shortened to 80 characters.")
	}
	a := alerterDraft{Name: name, Enabled: o.BoolOr(true, "active"), UptimeDefault: o.Bool("isDefault", "is_default"),
		Types: []string{"uptime_monitor", "uptime_certificate"}, MinLevel: "info", SendResolved: true}
	typ := o.Str("type")
	p, ok := findProvider(typ)
	if !ok {
		if prefix, ok := kumaApprise[strings.ToLower(typ)]; ok {
			reasons = append(reasons, fmt.Sprintf("Kuma's %s notifications are sent through Apprise here: add an Apprise Alerter with a %s… URL by hand.", typ, prefix))
		} else {
			reasons = append(reasons, fmt.Sprintf("WeManageIt has no destination for Kuma's %q notifications; add it as an Apprise or template webhook Alerter by hand.", typ))
		}
		return a, notes, reasons
	}
	a.Kind = p.Kind
	k, known := kinds[p.Kind]
	if !known && !slices.Contains(builtinAlerterKinds, p.Kind) {
		reasons = append(reasons, fmt.Sprintf("This Core has no %s Alerter kind.", p.Kind))
		return a, notes, reasons
	}
	d := &a.Destination
	builtin := slices.Contains(builtinAlerterKinds, p.Kind)
	if !builtin {
		d.Fields = map[string]string{}
	}
	for _, pair := range p.Fields {
		v := strings.TrimSpace(o.Str(pair[0]))
		if v == "" {
			continue
		}
		if builtin {
			d.set(pair[1], v)
		} else {
			d.Fields[pair[1]] = v
		}
	}
	// Settings that do not map one to one.
	switch p.Kind {
	case "telegram":
		if base := o.Str("telegramServerUrl"); base != "" && strings.TrimRight(base, "/") != "https://api.telegram.org" {
			d.URL = base
		}
		if o.Str("telegramMessageThreadID") != "" {
			notes = append(notes, "Kuma's message thread is not used; messages go to the chat.")
		}
	case "ntfy":
		server := strings.TrimRight(o.Str("ntfyserverurl"), "/")
		if server == "" {
			server = "https://ntfy.sh"
		}
		if topic := o.Str("ntfytopic"); topic != "" {
			d.URL = server + "/" + url.PathEscape(topic)
		}
		// ntfy.js sends credentials only for these two methods.
		switch o.Str("ntfyAuthenticationMethod") {
		case "accessToken":
			d.Token = o.Str("ntfyaccesstoken")
		case "usernamePassword":
			d.Username, d.Password = o.Str("ntfyusername"), o.Str("ntfypassword")
		}
	case "apprise":
		if appriseURL == "" {
			reasons = append(reasons, "Enter the address of your Apprise API above: Kuma ran Apprise itself, WeManageIt sends to an Apprise API server.")
		}
		d.URL = appriseURL
	case "email":
		d.Port = o.Int("smtpPort")
		if d.Port == 0 {
			d.Port = 587
		}
		d.Security = "starttls"
		if o.Bool("smtpSecure") {
			d.Security = "tls"
		}
		for _, key := range []string{"smtpTo", "smtpCC", "smtpBCC"} {
			for _, to := range strings.Split(o.Str(key), ",") {
				if to = strings.TrimSpace(to); to != "" {
					d.To = append(d.To, to)
				}
			}
		}
		if o.Str("smtpCC")+o.Str("smtpBCC") != "" {
			notes = append(notes, "Kuma's CC and BCC addresses became ordinary recipients.")
		}
		if o.Bool("smtpIgnoreTLSError") {
			notes = append(notes, "Kuma ignored certificate errors; WeManageIt checks the mail server's certificate.")
		}
		if o.Str("customSubject", "smtpSubject")+o.Str("customBody", "smtpBody") != "" {
			notes = append(notes, "Kuma's subject and body templates are not used.")
		}
		if _, err := mail.ParseAddress(d.From); err != nil && d.From != "" {
			reasons = append(reasons, "The sender address is not valid.")
		}
	case "webhook":
		var headers map[string]any
		if o.JSON(&headers, "webhookAdditionalHeaders") && len(headers) > 0 {
			d.Headers = map[string]string{}
			for k, v := range headers {
				d.Headers[k] = fmt.Sprint(v)
			}
		}
		switch o.Str("webhookContentType") {
		case "custom":
			notes = append(notes, "Kuma's custom body is not converted: WeManageIt sends its own JSON. Use a template webhook Alerter for a custom body.")
		case "form-data":
			notes = append(notes, "Kuma sent form data; WeManageIt sends JSON.")
		}
	case "wecom":
		if key := o.Str("weComBotKey"); key != "" {
			d.Fields["webhookUrl"] = "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=" + url.QueryEscape(key)
		}
	case "goalert":
		if base, token := strings.TrimRight(o.Str("goAlertBaseURL"), "/"), o.Str("goAlertToken"); base != "" && token != "" {
			d.Fields["url"] = base + "/api/v2/generic/incoming?token=" + url.QueryEscape(token)
		}
	case "bark":
		if endpoint := o.Str("barkEndpoint"); endpoint != "" {
			if u, err := url.Parse(endpoint); err == nil && u.Host != "" {
				parts := strings.Split(strings.Trim(u.Path, "/"), "/")
				d.Fields["deviceKey"] = parts[len(parts)-1]
				u.Path = strings.TrimSuffix(strings.TrimRight(u.Path, "/"), "/"+parts[len(parts)-1])
				d.Fields["url"] = strings.TrimRight(u.String(), "/")
			}
		}
	case "octopush":
		if o.Str("octopushVersion") == "1" {
			d.Fields["apiLogin"], d.Fields["apiKey"] = o.Str("octopushDMLogin"), o.Str("octopushDMAPIKey")
			d.Fields["phoneNumber"], d.Fields["sender"] = o.Str("octopushDMPhoneNumber"), o.Str("octopushDMSenderName")
			notes = append(notes, "Kuma used Octopush's first API; the current one is used.")
		}
	case "lunasea":
		if strings.EqualFold(o.Str("lunaseaTarget"), "user") {
			d.Fields["id"] = o.Str("lunaseaUserID")
		} else {
			d.Fields["id"] = o.Str("lunaseaDevice")
		}
	case "serwersms":
		// Kuma sends to phone numbers only (serwersms.js).
		d.Fields["recipientType"] = "phone"
	case "callmebot":
		reasons = append(reasons, "Kuma keeps CallMeBot as one address; enter its parts in a CallMeBot Alerter by hand.")
	}
	if !builtin {
		// Fill what is still empty from Kuma keys that end with the field's
		// name (Kuma prefixes its keys with the provider's name).
		for _, f := range k.Fields {
			if d.Fields[f.Key] != "" {
				continue
			}
			want := strings.ToLower(f.Key)
			var found []string
			for key := range o {
				l := strings.ToLower(key)
				if strings.HasSuffix(l, want) && l != "type" && l != "name" && l != "id" && o.Str(key) != "" {
					found = append(found, key)
				}
			}
			if len(found) == 1 {
				d.Fields[f.Key] = strings.TrimSpace(o.Str(found[0]))
			}
		}
		for key, v := range d.Fields {
			i := slices.IndexFunc(k.Fields, func(f alertKindField) bool { return f.Key == key })
			if i < 0 {
				delete(d.Fields, key)
				continue
			}
			f := k.Fields[i]
			switch f.Type {
			case "bool":
				b := strings.ToLower(v)
				d.Fields[key] = fmt.Sprint(b == "true" || b == "1" || b == "yes")
			case "select":
				if !slices.Contains(f.Options, v) {
					if l := strings.ToLower(v); slices.Contains(f.Options, l) {
						d.Fields[key] = l
					} else {
						delete(d.Fields, key)
						notes = append(notes, fmt.Sprintf("Kuma's %s %q is not offered here; the default is used.", strings.ToLower(f.Label), v))
					}
				}
			case "number":
				if strings.Trim(v, "0123456789") != "" {
					delete(d.Fields, key)
				}
			default:
				if f.Type != "textarea" && strings.ContainsAny(v, "\r\n") {
					d.Fields[key] = strings.Join(strings.Fields(v), " ")
				}
			}
		}
		missing := []string{}
		for _, f := range k.Fields {
			if f.Required && d.Fields[f.Key] == "" && f.Default == "" {
				missing = append(missing, strings.ToLower(f.Label))
			}
		}
		if len(missing) > 0 {
			reasons = append(reasons, "Kuma's settings lack "+strings.Join(missing, ", ")+".")
		}
	} else {
		switch p.Kind {
		case "slack", "discord", "webhook", "ntfy", "gotify":
			if d.URL == "" {
				reasons = append(reasons, "Kuma's settings lack the address.")
			}
		case "telegram":
			if d.Token == "" || d.ChatID == "" {
				reasons = append(reasons, "Kuma's settings lack the bot token or chat ID.")
			}
		case "email":
			if d.Host == "" || d.From == "" || len(d.To) == 0 {
				reasons = append(reasons, "Kuma's settings lack the SMTP host, sender or recipients.")
			}
		}
	}
	if p.Kuma == "mattermost" {
		notes = append(notes, "Mattermost is reached through its Slack-compatible webhook.")
	}
	if label := k.Label; label != "" && k.Preset {
		notes = append(notes, "Sent through the "+label+" template preset.")
	}
	return a, notes, reasons
}

// kumaNotificationConfig turns an Alerter back into a Kuma notification
// config for the export. secrets includes write-only settings.
func kumaNotificationConfig(name, kind string, enabled, isDefault bool, d alerterDest, kinds map[string]alertKind, secrets bool) (map[string]any, bool) {
	p, ok := providerForKind(kind)
	if !ok {
		return nil, false
	}
	cfg := map[string]any{"name": name, "type": p.Kuma, "isDefault": isDefault, "active": enabled, "applyExisting": false}
	secret := map[string]bool{}
	for _, s := range builtinSecrets[kind] {
		secret[s] = true
	}
	for _, f := range kinds[kind].Fields {
		if f.Type == "secret" {
			secret[f.Key] = true
		}
	}
	builtin := slices.Contains(builtinAlerterKinds, kind)
	put := func(kumaKey, key, v string) {
		if v == "" || (secret[key] && !secrets) {
			return
		}
		cfg[kumaKey] = v
	}
	for _, pair := range p.Fields {
		if builtin {
			put(pair[0], pair[1], d.get(pair[1]))
		} else {
			put(pair[0], pair[1], d.Fields[pair[1]])
		}
	}
	switch kind {
	case "ntfy":
		if u, err := url.Parse(d.URL); err == nil && u.Host != "" {
			parts := strings.Split(strings.Trim(u.Path, "/"), "/")
			topic := parts[len(parts)-1]
			u.Path = strings.TrimSuffix(strings.TrimRight(u.Path, "/"), "/"+topic)
			cfg["ntfyserverurl"], cfg["ntfytopic"] = strings.TrimRight(u.String(), "/"), topic
		}
		cfg["ntfyPriority"] = 5
		if d.Username != "" {
			cfg["ntfyAuthenticationMethod"], cfg["ntfyusername"] = "usernamePassword", d.Username
			put("ntfypassword", "password", d.Password)
		} else if d.Token != "" && secrets {
			cfg["ntfyAuthenticationMethod"], cfg["ntfyaccesstoken"] = "accessToken", d.Token
		}
	case "email":
		cfg["smtpPort"] = d.Port
		cfg["smtpSecure"] = d.Security == "tls"
		cfg["smtpTo"] = strings.Join(d.To, ", ")
	case "telegram":
		if d.URL != "" {
			cfg["telegramServerUrl"] = d.URL
		}
	case "wecom":
		if u, err := url.Parse(d.Fields["webhookUrl"]); err == nil && secrets {
			cfg["weComBotKey"] = u.Query().Get("key")
		}
	case "goalert":
		if u, err := url.Parse(d.Fields["url"]); err == nil && secrets {
			cfg["goAlertToken"] = u.Query().Get("token")
			u.RawQuery, u.Path = "", strings.TrimSuffix(u.Path, "/api/v2/generic/incoming")
			cfg["goAlertBaseURL"] = u.String()
		}
	case "bark":
		if d.Fields["url"] != "" && (secrets || !secret["deviceKey"]) {
			cfg["barkEndpoint"] = strings.TrimRight(d.Fields["url"], "/") + "/" + d.Fields["deviceKey"]
		}
	case "webhook":
		cfg["webhookContentType"] = "json"
		if len(d.Headers) > 0 && secrets {
			b, _ := json.Marshal(d.Headers)
			cfg["webhookAdditionalHeaders"] = string(b)
		}
	}
	return cfg, true
}

// sortedKeys lists a map's keys in order.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
