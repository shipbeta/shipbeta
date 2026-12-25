# Share a build with testers

Upload a build, choose **Share**, and send the link or let people scan the code. They open it on their phone and tap Install.

## What can be installed

| File | Installs from a link? |
|---|---|
| APK | Yes |
| IPA: Ad Hoc or Development | Only on iPhones registered in its provisioning profile |
| IPA: Enterprise | Yes, within your organization |
| IPA: App Store | No, use TestFlight |
| AAB | No, export an APK |

## Choose who can open it

| Setting | Who gets in |
|---|---|
| Anyone with the link | Everyone you or they send it to |
| Password | People who know the password |
| A tester group | Only people on that list, after they confirm their email |

You can add an end date and a limit on installs to any link, and choose whether it always installs the newest build.

## Tester groups

Tester groups, emailed invites and password resets need an [SMTP service](install.md#email).

Create a group on the **Testers** page, then choose it under "Who can open it" when you share a build. Testers don't need an account: they sign in with a link sent to their email. Removing someone locks them out right away.

## iPhone device IDs

Ad Hoc and Development builds only run on devices in your Apple developer account.

1. Send testers the registration link from the **Devices** page. They can also register from the install page of any iPhone build.
2. Export the new devices and upload the file under "Register Multiple Devices" in your Apple account.
3. Export your app from Xcode again and upload it. Install pages now tell each tester whether the build includes their iPhone.

ShipBeta asks for the device ID and model only, and checks that an Apple device signed the answer.

## How link rules work

- An install counts when someone starts it. Retrying the same install isn't counted again.
- Turning off a link or changing its password also stops install pages that are already open. A download that was started in the last 15 minutes can still finish.
- Build files and links are private, but anyone you give a link to can pass it on. Add a password or a limit if that matters.
