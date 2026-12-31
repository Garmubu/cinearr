# Indexer list file

Cinearr saves its indexers in a file and reads them on another installation (*Indexers › Export the list*, *Import a list*). Any application may use the same format to exchange its indexers with Cinearr. This page describes version 1.

The file is a JSON object, in UTF-8, with the extension `.json`. **It holds passwords, API keys and cookies in clear text**: an application that makes one must say so to its user, and never write its content in a log.

## Example

```json
{
  "format": "indexer-list",
  "version": 1,
  "exportedBy": "Cinearr 0.9.1",
  "exportedAt": "2026-12-31T14:10:00Z",
  "indexers": [
    {
      "kind": "cardigann",
      "definitionId": "example",
      "name": "Example",
      "enabled": true,
      "priority": 25,
      "baseUrl": "",
      "apiKey": "",
      "private": false,
      "noProxy": false,
      "settings": {}
    },
    {
      "kind": "cardigann",
      "definitionId": "example-tracker",
      "name": "Example Tracker",
      "enabled": false,
      "priority": 10,
      "baseUrl": "https://tracker.example.org/",
      "apiKey": "",
      "private": true,
      "noProxy": true,
      "settings": {
        "freeleech": "true",
        "password": "example password",
        "sort": "created",
        "username": "example user"
      }
    },
    {
      "kind": "torznab",
      "definitionId": "",
      "name": "Example feed",
      "enabled": true,
      "priority": 30,
      "baseUrl": "http://127.0.0.1:9117/api/v2.0/indexers/example/results/torznab/",
      "apiKey": "example key",
      "private": true,
      "noProxy": false,
      "settings": {}
    },
    {
      "kind": "native",
      "definitionId": "knaben",
      "name": "Knaben",
      "enabled": true,
      "priority": 40,
      "baseUrl": "",
      "apiKey": "",
      "private": false,
      "noProxy": false,
      "settings": {}
    }
  ]
}
```

## The file

| Field | Type | Content |
|---|---|---|
| `format` | text | Always `indexer-list`. |
| `version` | number | Version of the format: `1`. |
| `exportedBy` | text | Application that made the file and its version, for information. |
| `exportedAt` | text | Date and time of the export in UTC, as in the example, for information. |
| `indexers` | list | The indexers, those disabled included. |

## An indexer

Cinearr writes every field. One that is missing has the value of the last column.

| Field | Type | Content | Missing |
|---|---|---|---|
| `kind` | text | `cardigann`: a site read with a [definition of the Prowlarr project](https://github.com/Prowlarr/Indexers). `torznab`: a Torznab feed (Jackett, Prowlarr…). `native`: a site that the application reads with its own code. | not supported |
| `definitionId` | text | For `cardigann`, the `id` of the definition. For `native`, the id of the site in [`internal/indexer/native`](../internal/indexer/native). Empty for `torznab`. | empty |
| `name` | text | Name shown to the user. | `definitionId` |
| `enabled` | true or false | Whether the indexer is used in the searches. | `true` |
| `priority` | number | From 1 (preferred) to 50 (last resort). | `25` |
| `baseUrl` | text | Address of the site, in `http` or `https`, with a slash at the end. Empty: the first address of the definition. For `torznab`, the address of the feed, with or without `/api` at the end. | empty |
| `apiKey` | text | Key of the feed, for `torznab`. The other kinds have theirs in `settings`. | empty |
| `private` | true or false | Whether the site is a private tracker. For `cardigann` and `native`, this is for information: the definition decides. | `false` |
| `noProxy` | true or false | Whether the site is reached directly when the application uses a proxy. | `false` |
| `settings` | object | Fields of the definition, under the names they have in it. Every value is a text: `"true"` or `"false"` for a checkbox, the key of the option for a list, the keys separated by commas for a list with several choices. | empty |

## Reading a file

- A field that is not in these tables is ignored.
- An indexer whose `kind` or definition is unknown to the application, or whose address is not in `http` or `https`, is left aside and reported to the user. The others are imported.
- A file with a higher `version` is refused, with a message that asks to update the application.
- A file that is not valid, or in which a field has another type than above, is refused as a whole: nothing is changed.
- Two indexers are the same one when they have the same `kind` and the same `definitionId` or, for `torznab`, the same address. A site may be there twice, with two accounts: Cinearr then compares the names, then the order.
- Cinearr shows what the file holds and changes nothing until the user agrees. It never removes an indexer that is not in the file. It refuses a file of more than 1 MB.

## What the file does not hold

The ids that the application gives to its indexers, the settings of the proxy, the categories, the pauses of the sites that fail and the open sessions. The definitions are not in it either: one written by the user has to be copied to the other installation first.

## Changes of the format

A new field does not change the version, since the applications that do not know it ignore it. The version changes when a file can no longer be read as described here.
