"""HTML -> markdown for the research fetcher, in a process of its own.

The fetcher (server.py) holds what a web page must not get: the search API
key, the socket on which the host answers approval requests, and a network
connection to everywhere. The HTML of a page is whatever its server sends,
and the parser that reads it (trafilatura on lxml/libxml2, C code) is the
largest piece of software that touches it. So it does not run in the fetcher:
extract.py starts this script once per page, writes the page to its stdin
and reads the text from its stdout.

Before the first byte of the page is read, the process gives up what a
parser does not need (isolate):

  * no network and no other processes: a seccomp filter refuses the system
    calls that create or use sockets (also the approval socket in /tmp),
    start a program, signal or inspect another process, and remove or rename
    files. The filter cannot be taken off again and holds for every thread
    and child.
  * nothing written to files (RLIMIT_FSIZE 0), limited memory and CPU time
  * nothing to find: the environment is empty (extract.py starts it that
    way), and the fetcher makes itself unreadable for other processes of its
    user (PR_SET_DUMPABLE in server.py), so /proc/<fetcher>/environ and its
    memory stay closed.

If the filter cannot be installed (an architecture without a syscall table
below), the script exits with EXIT_NO_ISOLATION and never parses; the
fetcher then returns the page as it came.

stdin:  one line with the URL of the page, then the HTML (UTF-8) until EOF
stdout: the extracted markdown (UTF-8), empty if there is none
"""

from __future__ import annotations

import ctypes
import errno
import platform
import resource
import struct
import sys

EXIT_NO_ISOLATION = 3
MEMORY_LIMIT = 1024 * 1024 * 1024  # bytes of address space
CPU_LIMIT = 30  # seconds

# The refused system calls, by number, per architecture (the images are
# built for these two). AUDIT_ARCH_* identifies the calling convention: a
# call made any other way (32-bit int 0x80 on x86-64) ends the process.
SYSCALLS = {
    "x86_64": (0xC000003E, {
        "socket": 41, "connect": 42, "accept": 43, "sendto": 44, "sendmsg": 46, "bind": 49, "listen": 50,
        "socketpair": 53, "accept4": 288, "sendmmsg": 307,
        "execve": 59, "execveat": 322,
        "kill": 62, "tkill": 200, "tgkill": 234, "pidfd_send_signal": 424,
        "rt_sigqueueinfo": 129, "rt_tgsigqueueinfo": 297,
        "ptrace": 101, "process_vm_readv": 310, "process_vm_writev": 311,
        "pidfd_open": 434, "pidfd_getfd": 438, "process_madvise": 440,
        "io_uring_setup": 425,
        "rename": 82, "unlink": 87, "unlinkat": 263, "renameat": 264, "renameat2": 316,
    }),
    "aarch64": (0xC00000B7, {
        "socket": 198, "socketpair": 199, "bind": 200, "listen": 201, "accept": 202, "connect": 203,
        "sendto": 206, "sendmsg": 211, "accept4": 242, "sendmmsg": 269,
        "execve": 221, "execveat": 281,
        "kill": 129, "tkill": 130, "tgkill": 131, "pidfd_send_signal": 424,
        "rt_sigqueueinfo": 138, "rt_tgsigqueueinfo": 240,
        "ptrace": 117, "process_vm_readv": 270, "process_vm_writev": 271,
        "pidfd_open": 434, "pidfd_getfd": 438, "process_madvise": 440,
        "io_uring_setup": 425,
        "unlinkat": 35, "renameat": 38, "renameat2": 276,
    }),
}
X32_SYSCALL_BIT = 0x40000000  # x86-64 only: the same calls under other numbers

# classic BPF, as the kernel's seccomp takes it (linux/filter.h, linux/seccomp.h)
_LD_ABS, _JEQ, _JGE, _RET = 0x20, 0x15, 0x35, 0x06
_NR, _ARCH = 0, 4  # offsets in struct seccomp_data
_ALLOW, _KILL_PROCESS, _ERRNO = 0x7FFF0000, 0x80000000, 0x00050000
_PR_SET_SECCOMP, _PR_SET_NO_NEW_PRIVS, _SECCOMP_MODE_FILTER = 22, 38, 2


def seccomp_program(machine: str) -> bytes:
    """The filter for one architecture as an array of struct sock_filter.
    Raises KeyError for an architecture without a table."""
    arch, calls = SYSCALLS[machine]
    numbers = sorted(set(calls.values()))

    def ins(code: int, k: int, jt: int = 0, jf: int = 0) -> bytes:
        return struct.pack("=HBBI", code, jt, jf, k)

    prog = [ins(_LD_ABS, _ARCH), ins(_JEQ, arch, jt=1), ins(_RET, _KILL_PROCESS), ins(_LD_ABS, _NR)]
    n = len(numbers)
    if machine == "x86_64":
        prog.append(ins(_JGE, X32_SYSCALL_BIT, jt=n + 1))
    for i, nr in enumerate(numbers):
        prog.append(ins(_JEQ, nr, jt=n - i))  # to the last instruction
    prog += [ins(_RET, _ALLOW), ins(_RET, _ERRNO | errno.EPERM)]
    return b"".join(prog)


class _SockFprog(ctypes.Structure):
    _fields_ = [("len", ctypes.c_ushort), ("filter", ctypes.c_void_p)]


def install_seccomp(machine: str | None = None) -> None:
    """Install the filter for this process. Raises OSError or KeyError if
    that is not possible."""
    program = seccomp_program(machine or platform.machine())
    libc = ctypes.CDLL(None, use_errno=True)
    libc.prctl.argtypes = [ctypes.c_int, ctypes.c_ulong, ctypes.c_ulong, ctypes.c_ulong, ctypes.c_ulong]
    libc.prctl.restype = ctypes.c_int
    buf = ctypes.create_string_buffer(program, len(program))
    fprog = _SockFprog(len(program) // 8, ctypes.addressof(buf))
    if libc.prctl(_PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) != 0:
        raise OSError(ctypes.get_errno(), "prctl(PR_SET_NO_NEW_PRIVS)")
    if libc.prctl(_PR_SET_SECCOMP, _SECCOMP_MODE_FILTER, ctypes.addressof(fprog), 0, 0) != 0:
        raise OSError(ctypes.get_errno(), "prctl(PR_SET_SECCOMP)")


def isolate() -> None:
    """Give up everything the parser does not need (see the module
    docstring). Raises if the seccomp filter cannot be installed."""
    for limit, value in ((resource.RLIMIT_AS, MEMORY_LIMIT), (resource.RLIMIT_CPU, CPU_LIMIT),
                         (resource.RLIMIT_FSIZE, 0), (resource.RLIMIT_CORE, 0)):
        try:
            resource.setrlimit(limit, (value, value))
        except (ValueError, OSError):
            pass  # a lower limit is already set
    install_seccomp()


def main() -> int:
    # the parser and what it loads, before the filter: imports only read files
    import trafilatura

    try:
        isolate()
    except (OSError, KeyError):
        return EXIT_NO_ISOLATION
    url = sys.stdin.buffer.readline().decode("utf-8", "replace").strip()
    html = sys.stdin.buffer.read().decode("utf-8", "replace")
    text = trafilatura.extract(html, output_format="markdown", include_links=True, include_tables=True,
                               url=url or None)
    sys.stdout.buffer.write((text or "").encode("utf-8", "replace"))
    sys.stdout.buffer.flush()
    return 0


if __name__ == "__main__":
    sys.exit(main())
