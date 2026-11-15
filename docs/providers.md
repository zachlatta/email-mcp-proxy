# Provider reference links

The connect page keeps provider instructions beside the login form. Review these sources when updating presets; provider rules change.

| Provider | Official reference |
|---|---|
| Yahoo | [IMAP/SMTP](https://help.yahoo.com/kb/imap-settings-sln4075.html), [app passwords](https://help.yahoo.com/kb/SLN15241.html) |
| Gmail | [App passwords and eligibility](https://support.google.com/accounts/answer/185833) |
| Outlook | [IMAP/SMTP requires OAuth2](https://support.microsoft.com/en-us/outlook/pop-imap-and-smtp-settings-for-outlook-com), [provider OAuth integration](https://learn.microsoft.com/en-us/exchange/client-developer/legacy-protocols/how-to-authenticate-an-imap-pop-smtp-application-by-using-oauth/) |
| iCloud | [App-specific passwords](https://support.apple.com/en-us/102654) |
| AOL | [App passwords](https://help.aol.com/articles/create-and-manage-app-password) |
| Fastmail | [App password creation, scope and plan limits](https://www.fastmail.help/hc/en-us/articles/360058752854-App-passwords) |
| Zoho | [Two-factor authentication and application-specific passwords](https://www.zoho.com/mail/help/adminconsole/two-factor-authentication.html) |

Yahoo's IMAP source, Google's eligibility rules, Fastmail's creation steps, Zoho's app-password rules and Microsoft's OAuth requirement were checked during build. Some official pages throttle automated retrieval; app-password generation remains subject to the provider's current UI and eligibility. Microsoft is intentionally unavailable through password authentication.
