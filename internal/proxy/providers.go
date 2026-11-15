package proxy

type Provider struct {
	ID, Name, IMAP, SMTP, Instructions, URL string
	Disabled                                bool
}

var Providers = []Provider{
	{"yahoo", "Yahoo", "imap.mail.yahoo.com:993", "smtp.mail.yahoo.com:465", "Open Yahoo Account Security, generate an app password named Email MCP Proxy, and paste it here. Use your full email address. Do not use your normal Yahoo password. If generation is unavailable, follow Yahoo's account eligibility guidance.", "https://help.yahoo.com/kb/SLN15241.html", false},
	{"gmail", "Gmail", "imap.gmail.com:993", "smtp.gmail.com:465", "Enable 2-Step Verification, then open Google Account App passwords and create one for Email MCP Proxy. Paste the 16-character password. Managed accounts, security-key-only accounts and Advanced Protection may not permit app passwords.", "https://support.google.com/accounts/answer/185833", false},
	{"outlook", "Outlook / Hotmail", "outlook.office365.com:993", "smtp-mail.outlook.com:587", "Microsoft requires OAuth2 / Modern Authentication for IMAP. App-password login is unsupported. This preset is informational until provider OAuth is implemented; do not enter a Microsoft password.", "https://support.microsoft.com/en-us/outlook/pop-imap-and-smtp-settings-for-outlook-com", true},
	{"icloud", "iCloud", "imap.mail.me.com:993", "smtp.mail.me.com:587", "Enable two-factor authentication. At account.apple.com, open Sign-In and Security → App-Specific Passwords → Generate an app-specific password. Use your full iCloud Mail address here.", "https://support.apple.com/en-us/102654", false},
	{"aol", "AOL", "imap.aol.com:993", "smtp.aol.com:465", "Open AOL Account Security, generate a third-party app password for Email MCP Proxy, and paste it here with your full AOL email address.", "https://help.aol.com/articles/create-and-manage-app-password", false},
	{"fastmail", "Fastmail", "imap.fastmail.com:993", "smtp.fastmail.com:465", "Settings → Privacy & Security → Connected apps & API tokens → Manage app passwords and access → New app password. Grant Mail access. Basic plans do not support third-party IMAP/SMTP.", "https://www.fastmail.help/hc/en-us/articles/360058752854-App-passwords", false},
	{"zoho", "Zoho", "imap.zoho.com:993", "smtp.zoho.com:465", "In Zoho Accounts security settings, generate an application-specific password. Enable IMAP in Mail settings; plan restrictions apply. These defaults use the US data center; use Custom for regional or organization-specific hosts.", "https://www.zoho.com/mail/help/adminconsole/two-factor-authentication.html", false},
	{"custom", "Custom IMAP / SMTP", "", "", "Use a dedicated app password from your provider. Enter host:port: IMAP implicit TLS on 993; SMTP implicit TLS on 465 or mandatory STARTTLS on 587. Public endpoints only.", "", false},
}
