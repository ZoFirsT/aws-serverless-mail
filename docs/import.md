# Moving mail from another host

`mailctl import` puts mail that was exported to files into a mailbox on the platform, with its folders, dates, read state, stars and attachments.
The owner of the old mailbox makes the export with their own mail program, so the operator never needs their password.

## 1. Order of a move

1. Add the domain and create the mailboxes ([DNS setup](dns-setup.md)), but **do not change the MX record yet**. Mail keeps arriving at the old host.
2. Export the old mailbox (section 2) and import it (section 3).
3. Change the MX record. Mail now arrives here; a sender with the old record in its cache can still deliver to the old host for a while.
4. After a day or two, export again and import again. Only the mail that is new since the first time is added.
5. Close the old mailbox only after its owner has looked at the result.

The list shows messages in the order they were added, so import before the MX record changes: old mail then lies below new mail.

Contacts, calendars and mail filters are not moved; the platform has none of them.

## 2. Export the old mailbox

### With Thunderbird (recommended)

It works with every host that offers IMAP, and it is the only way listed here that keeps read state and stars.

1. Add the old mailbox to [Thunderbird](https://www.thunderbird.net/) as an **IMAP** account. Microsoft 365 asks for a sign-in in the browser; other hosts take the mailbox password, and some want IMAP, or access for other mail programs, switched on first.
2. Install the add-on **ImportExportTools NG**.
3. Under **Local Folders**, make a folder for the move, and copy every folder of the account into it. This downloads all messages and stores their read state, which the files of an IMAP account do not have. Wait until it is done.
4. Export that folder with its subfolders as **mbox files**, with the add-on's option that keeps the folder structure. Do not choose EML: the add-on damages some older messages in that format.
5. Compare the number of messages per folder with the old mailbox, then hand over the exported folder as a ZIP file. It holds all of the mail: pass it on over a channel that fits that.

### Other sources

| Source | What to hand over | Read state |
|---|---|---|
| Apple Mail | **Mailbox → Export Mailbox** for each folder: the `.mbox` packages | Not kept |
| Outlook for Windows | A `.pst` file. Convert it first with `readpst -r -o <folder> <file>.pst` (Homebrew: `libpst`) | Unread mail is marked read |
| A webmail that saves messages | `.eml` files, in one folder per mail folder | Not kept |

A message whose state is not in the export counts as read.

## 3. Import

Unpack the export, then look at what would happen. Nothing is written without `--yes`:

```bash
cd backend
AWS_PROFILE=<profile> go run ./cmd/mailctl import alice@example.com ~/Downloads/export
```

```
FOLDER IN THE EXPORT  GOES TO               MESSAGES  NEW   UNREAD  SIZE
Clients/2025          Clients/2025 (new folder)  40   40    0       12.0 MB
INBOX                 Inbox                 8120      8120  14      1.1 GB
Sent Items            Sent                  2310      2310  0       640.3 MB

To import into alice@example.com: 10470 messages, 1.7 GB.
Nothing was written. Run the command again with --yes to import.
```

Check the address, the folders and the files it could not read. Then run it again with `--yes`.

- **Folders:** the usual names (Sent Items, Deleted Items, Junk Email and so on) go to the system folders; the others are created. For a name it does not know, as in another language, add `--folder "Posteingang=inbox"`, once per folder. The targets are `inbox`, `sent`, `drafts`, `junk`, `trash` and `archive`.
- **Space:** it stops before writing anything when the mail does not fit in the mailbox's quota, and says how much it needs. A super admin sets a larger quota in the admin panel.
- **Time:** about five messages a second, so 10,000 take about half an hour. If the AWS sign-in ends before that, sign in and run the command again.
- **Stopped halfway?** Run the same command again: it goes on where it stopped. A message that was imported once is not imported again, also when it was moved at the old host, or moved or deleted here, since. Export the same folders each time.
- **Junk and Trash** are emptied 30 days after the import, as for all mail.
- **Left out:** messages above 50 MB, listed with their folder and size, and messages the mail program had deleted already. A message that is in one folder twice is imported once.
- **A warning about lines that may begin a message** means that the program that made the export wrote some separators in a way the import does not know. Look at the export before you go on, or make it with another program.
- **Limits:** 500,000 messages and 1,000 folders at a time. Import a part of a larger export by naming its folder.
- Imported mail is not scanned for viruses and spam again.
- Importing sends no automatic replies and forwards nothing.
- The import is in the domain's audit log (`mail.import`).

Delete the export once the owner has checked the mailbox.
