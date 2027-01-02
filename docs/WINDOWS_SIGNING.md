# Signing the Windows build, and checking that updates work

Two separate things, both covered here:

1. **Signing** stops the "Windows protected your PC" warning and is what
   winget reviewers expect. It does not affect whether an update installs.
2. **The in-app update** works with or without signing. Part 3 is a test you
   can run today, before any certificate exists.

The release workflow already contains the signing steps. They are skipped
until the three secrets in Part 2 exist, so nothing breaks in the meantime.

## Part 1: Get a signing identity (once)

Certificate authorities no longer hand out a certificate file you can store
as a secret; the key must live on hardware or in a cloud service. The
workflow uses Microsoft's cloud service, **Azure Artifact Signing** (called
Trusted Signing until recently), because it needs no hardware and works from
GitHub Actions.

> Check before you start: it has a monthly fee (about $10 on the basic plan
> when this was written) and is only open to some countries, with separate
> rules for individuals and companies. The current rules are on Microsoft's
> "Artifact Signing" quickstart page. If you are not eligible, see
> "Alternatives" at the end.

In the [Azure portal](https://portal.azure.com):

1. Create a subscription if you have none (pay-as-you-go is enough).
2. Search for **Artifact Signing Accounts** and create one.
   - Pick a region and write down its **endpoint**, shown on the account's
     overview page, for example `https://eus.codesigning.azure.net/`.
   - Write down the **account name**.
3. On the account, open **Access control (IAM)** and give *yourself* the role
   **Artifact Signing Identity Verifier**. Without it the next step is greyed
   out.
4. Open **Identity validation** and start a **Public** validation, as an
   individual or an organisation. You will be asked for ID. This is the slow
   step: allow a few days. The name that is validated is the publisher name
   Windows shows to users.
5. When validation says *Completed*, open **Certificate profiles**, create a
   **Public Trust** profile from that validation, and write down the
   **profile name**.

Now create the login that GitHub will use:

6. Search for **App registrations**, choose **New registration**, name it
   `rawrequest-signing`, and register it. Write down its
   **Application (client) ID** and **Directory (tenant) ID**.
7. On the registration, open **Certificates & secrets**, choose
   **New client secret**, and copy the secret's **Value** now (it is shown
   once). Note its expiry date in your calendar; signing stops when it
   expires.
8. Back on the signing account, open **Access control (IAM)** and add the role
   **Artifact Signing Certificate Profile Signer** to `rawrequest-signing`.

## Part 2: Tell GitHub (once)

In the repository, open **Settings → Secrets and variables → Actions**.

Under **Secrets**, add:

| Name | Value |
| :--- | :--- |
| `AZURE_TENANT_ID` | Directory (tenant) ID from step 6 |
| `AZURE_CLIENT_ID` | Application (client) ID from step 6 |
| `AZURE_CLIENT_SECRET` | The secret value from step 7 |

Under **Variables**, add:

| Name | Value |
| :--- | :--- |
| `SIGNING_ENDPOINT` | The endpoint from step 2, e.g. `https://eus.codesigning.azure.net/` |
| `SIGNING_ACCOUNT` | The account name from step 2 |
| `SIGNING_PROFILE` | The profile name from step 5 |

That is all. The next release signs `RawRequest.exe`,
`rawrequest-updater.exe` and the installer, and the job fails if any of them
does not end up with a valid signature.

### Check a signed release

After the next `release/x.y.z` run, download the files from the draft release
on a Windows machine and run in PowerShell:

```powershell
Get-AuthenticodeSignature .\RawRequest-1.2.3-windows-setup.exe | Format-List Status, SignerCertificate
```

`Status` must be `Valid` and the certificate's subject must be the name you
validated. Do the same for `RawRequest.exe` inside the portable zip.

The first few downloads of a newly signed program can still show the
SmartScreen warning; it fades as the certificate gains reputation.

## Part 3: Check that the in-app update works on Windows

**How each kind of install updates.** Every download is first compared with
the checksum the release publishes in `SHA256SUMS.txt`; a file that does not
match is deleted and the update stops.

| Installed with | What the in-app update does |
| :--- | :--- |
| `install.ps1`, Scoop, or the portable zip unpacked somewhere you own | Replaces the files in the folder `RawRequest.exe` runs from. No administrator rights needed. |
| The setup program (`...-windows-setup.exe`, into Program Files) | Downloads the new setup program and runs it without windows. Windows asks for permission once ("Do you want to allow this app to make changes?"). Your PATH choice and a removed desktop shortcut are left as they were. |

The setup-program path is tested automatically on a Windows machine by the
"Windows update" workflow (`scripts/test-windows-installer-update.ps1`), with
a stand-in for the app. What that cannot show is the permission prompt
itself, so do the check below once with a real release.

To test it you need two published releases, an older one to start from and
a newer one to update to. Drafts and pre-releases are not offered as updates.

1. On a Windows machine (a virtual machine is fine), download the **older**
   release's `RawRequest-<old>-windows-portable.zip` and unpack it into a
   folder you own, for example `C:\Users\you\RawRequest`.
2. Start `RawRequest.exe` from that folder. Within a few seconds a card
   appears: "Update Available: v<new>".
3. Choose **Download**. A progress bar runs, then the button changes to
   **Restart to update**.
4. Choose it. The window closes, a small updater runs, and the app opens
   again by itself.
5. Confirm: the version button in the top bar shows the new version; your
   open tabs, history and secrets are still there; `RawRequest.exe version`
   in a terminal prints the new version.

If it goes wrong, these say why:

- `%APPDATA%\rawrequest\update\updater.log`: what the updater did.
- In the app, **⋮ → Export Diagnostic Logs…**.

Things worth trying once, because they are how it fails for real users:

- Repeat steps 2 to 5 with an install made by the **older** setup program.
  Expect one Windows permission prompt after step 4; with a signed release
  it names you as the verified publisher. Then check **Settings → Apps**
  shows the new version. Answer **No** to the prompt once as well: the old
  version should simply open again.
- Start the update while a second RawRequest window is open.
- Unpack into a path with a space in it (`C:\Users\you\My Tools\RawRequest`).
- With a signed release: confirm the updated `RawRequest.exe` is still signed
  (`Get-AuthenticodeSignature`), since the updater swaps the file.

## Alternatives to Azure

- **SignPath Foundation** signs open-source projects for free. It needs an
  application and their GitHub integration instead of the steps above; the
  workflow's two "Sign" steps would be replaced with SignPath's action.
- **A certificate on a USB token** from a certificate authority works for
  signing by hand with `signtool`, but cannot be used from GitHub's hosted
  runners.
