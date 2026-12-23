# The fetcher

The container behind the web tools `research_fetch` and `research_search`.
Who approves a fetch is described under [Approval on the host](web-approval.md).

## Threat model of the fetcher

The fetcher is the only container that accepts requests from the sandbox, processes content from the whole web and has a way to the public network, all at once.
So it is not only a way out but a target itself.

### What it holds

The key of the search provider, the socket through which the host approves requests, the way to the public network and one connection to the network of each running session.
It sees the URLs, search terms and page contents of all projects.
It does not have the key of the LLM server, the Docker socket or files of the host or of a project, nothing is mounted.

### Who attacks it

- The agent.
    The MCP endpoint can be reached without a login from every sandbox, for every process there.
    What comes from there (URLs, search terms, MCP messages) is input from an attacker.
- Every page it gets, and every server on the way there (redirects, headers, compressed answers, TLS).
- The answer of the search provider: titles, excerpts and URLs come from the web.

### Against the agent

The approval sits in the fetcher and is answered on the host, see [Approval on the host](web-approval.md).
The agent determines only the URL or the search term, never the method, headers or body.
The fetcher reads which session is asking from the sender address, not from the request.
The length of the URL and the search term, the size of a request, connections and waiting requests per session and open MCP sessions are limited.

### Against pages and servers

Private addresses are blocked, the first URL and every redirect are checked, and it connects to exactly the address that was checked.
It rejects local names (`localhost`, `*.localhost`, `*.local`, `*.home.arpa`, `*.internal`, so also `host.docker.internal`) even before the dialog: they never point to a public page, and `localhost` in the fetcher is not `localhost` of the sandbox, where `ocbox forward` puts ports.
Size, time and the number of redirects are limited.
It takes the character set of a page only from a fixed list (`CHARSETS`), otherwise it reads the page as UTF-8, and it rejects an answer that is compressed more than once: with a slow decoder or a few hundred bytes that unpack to gigabytes, one page could otherwise stop the research of all projects.
The HTML is read by a separate process without network, without the key and without access to the approval socket, see [Parser in the fetcher](#parser-in-the-fetcher).

### Hardening of the container

It runs as `nobody`, without capabilities, with `no-new-privileges`, a read-only root, a `/tmp` in memory and limits on memory and processes.

### The fetcher's way out

The block on private addresses in the fetcher is code in the process that handles pages from the whole web.
Whoever takes over the fetcher has already got past it.
So the fetcher has no way to the network itself: its networks are all internal (the session networks and `ocbox-fetch-net`), without a route to the outside, without an address on the host and without DNS.
It gets out only through the container `ocbox-fetch-egress`.

- The container runs from the fetcher image, but with another, small program (`fetch/egress.py`, standard library only).
    It does not get the `env` file, so it holds no search key, has no approval socket and is attached to no session network.
    A sandbox does not reach it.
- It can do two things: resolve a name and open a TCP tunnel to an address.
    There is a tunnel only to an IP address, never to a name, and only if the address is public.
    It rejects private ranges, the computer itself, link-local with the metadata endpoints, carrier NAT, multicast and IPv4 addresses of this kind wrapped in IPv6.
- It connects only over IPv4.
    An IPv6 address does not show whether it leads into the local network: networks give public IPv6 addresses to internal computers, and with NAT64 an internal IPv4 address looks like a public IPv6 address.
    A page that has only an IPv6 address cannot be fetched.
    A URL with an IPv6 address is rejected before the dialog.
- The fetcher gets pages on the port that the URL names, so the tunnel is not limited to 80 and 443.
    But the container rejects ports of services that are not the web: mail (25, 465, 587, IMAP, POP3), SSH and Telnet, DNS, FTP, file shares, LDAP, remote desktop and the usual ports of databases (`NOT_WEB_PORTS` in `fetch/egress.py`).
    So a compromised fetcher can neither send mail nor talk to other people's SSH servers.
    It still reaches any other port in the public network.
- If a name has an address that is not public, the container names none of its addresses, only the reason.
    So the fetcher does not learn where the names of the local network point.
- "Public" is a property of the address, not of the way.
    If the computer itself has a public address (a server in a data center) or the local network uses public address ranges, the tunnel reaches these destinations, too.
- It checks at the moment of connecting and on the address it connects to.
    Between check and connection there is no second name resolution that could return something else.
- The fetcher still checks itself (all addresses of a name must be public) and connects through the tunnel to exactly the address that was checked.
    TLS runs through the tunnel up to the server, so with HTTPS the container sees no content.
- `ocbox doctor` ends with an error if the fetcher is attached to a network with a route to the outside, and marks it with `(!)` if the container is not running.
    `ocbox` does not use a network named `ocbox-fetch-net` that is not internal: the start aborts.

### If it is compromised anyway

The attacker then has what the fetcher holds.
They reach the public network without approval.
They do not reach private addresses, the local network and services on the host directly.
They can use the search key, read the requests of all projects and talk to the ports of the sandboxes in the session networks (dev servers, debuggers).
They also see the proxy of the sandboxes and the LLM gateway there, but neither serves them: the proxy knows the addresses that the proxy, the fetcher and the gateway have in every session network, and denies requests from there before an allowlist applies.
The gateway demands the token of the respective session, which is only in its sandbox.
They can forge page contents and so control the agent.
They get files of a project only if an agent sends them.
They get onto the host only through a hole in Docker or in the kernel.

### What the fetcher does not check

The content of a page.
Text from there can contain instructions to the agent (prompt injection).
The boundary for that is the sandbox around the agent, not the fetcher.

### Without the fetcher

`OCBOX_FETCH=0` in `settings` does not start it.
The sandbox then has no web tools, and everything described here does not apply.

## Parser in the fetcher

The fetcher holds what a web page must not get: the key of the search provider, the socket through which the host approves requests, and through `ocbox-fetch-egress` a way to the public network.
The HTML of a page is arbitrary content from outside, and the parser that reads it (trafilatura on lxml and libxml2, C code) is the largest piece of software that comes into contact with it.
So it does not run in the fetcher: for every page, the fetcher starts a separate process (`fetch/extract_worker.py`), gives it the page on stdin and reads the text from stdout.

- Before the process reads the first byte of the page, it sets itself a seccomp filter that can no longer be taken off.
    The filter refuses the system calls for sockets (so network and the approval socket), for starting programs, for signals to and insight into other processes and for deleting and renaming files.
    The process can write nothing into files (`RLIMIT_FSIZE` 0), memory and CPU time are limited.
- The process gets an empty environment.
    The fetcher makes itself unreadable for other processes of its user (`PR_SET_DUMPABLE`), so `/proc/<pid>/environ` with the key and its memory stay closed to the parser.
- The fetcher reads for at most 30 seconds and a limited amount of text from a parser and then ends it.
    If the parser crashes, runs too long or the filter cannot be set, the agent gets the page unparsed, and the log (`ocbox fetchlog`) has the reason.
    Without the filter, nothing is ever parsed.
- The filter is a list of what is forbidden, not of what is permitted: the parser can still read all files that the user of the fetcher may read (in the fetcher image there is nothing secret among them).
    What it returns is text from a page of someone else, and that is what it was before.
    HTTP, TLS and the unpacking of the answer stay in the fetcher.
