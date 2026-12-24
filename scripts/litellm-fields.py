#!/usr/bin/env python3
"""Writes llm/litellm-fields.txt: the fields of a request that set the target,
the account or the prices of a LiteLLM server. The LLM gateway refuses them
(llm/body.go).

    pip download --no-deps --only-binary :all: -d /tmp/litellm litellm==<version>
    python3 -I scripts/litellm-fields.py /tmp/litellm/litellm-*.whl > llm/litellm-fields.txt

LiteLLM has two lists of them in litellm/proxy/auth/auth_utils.py and puts
both together from lists in several modules when it starts:
_BANNED_REQUEST_BODY_PARAMS is what it refuses from a client, and
_SECRET_RESOLVING_PARAMS adds what a deployment holds its credentials and
its target in. This script reads the same lists from the source in the wheel
and runs none of it: it follows names, imports, unions and the fields of a
class. When a new version writes a list in a way the script does not know, it
stops and says at which expression.
"""
import ast
import hashlib
import sys
import zipfile

SOURCE = "litellm.proxy.auth.auth_utils"
REFUSED = "_BANNED_REQUEST_BODY_PARAMS"
# what LiteLLM lets a client name in metadata, where it is a label
IN_METADATA = "_BANNED_PARAMS_ALLOWED_IN_METADATA"
# REFUSED and the fields of a deployment that LiteLLM takes from a client
# as the client's own
ALL = "_SECRET_RESOLVING_PARAMS"
# the classes a model of pydantic starts from: they have no fields
BASES = ("BaseModel", "LiteLLMBaseModel", "LiteLLMPydanticObjectBase")


def module(wheel, dotted):
    name = dotted.replace(".", "/")
    for path in (name + ".py", name + "/__init__.py"):
        if path in wheel.namelist():
            return ast.parse(wheel.read(path).decode())
    sys.exit("no module " + dotted)


def imported(tree, name):
    """The module a name comes from and what it is called there."""
    for node in ast.walk(tree):
        if isinstance(node, ast.ImportFrom) and node.module and node.level == 0:
            for alias in node.names:
                if (alias.asname or alias.name) == name:
                    return node.module, alias.name
    sys.exit("no definition of " + name)


def assigned(body, name):
    for node in body:
        targets = []
        if isinstance(node, ast.Assign):
            targets = node.targets
        elif isinstance(node, ast.AnnAssign) and node.value is not None:
            targets = [node.target]
        if any(isinstance(t, ast.Name) and t.id == name for t in targets):
            return node.value
    return None


def fields(wheel, tree, name, plain=False):
    """The fields of a class, with those of the classes it extends. plain: a
    field must not be declared with a call, which could give it another name."""
    for node in tree.body:
        if isinstance(node, ast.ClassDef) and node.name == name:
            found = []
            for base in node.bases:
                if isinstance(base, ast.Name) and base.id not in BASES:
                    found += fields(wheel, tree, base.id, plain)
            own = [i for i in node.body if isinstance(i, ast.AnnAssign) and isinstance(i.target, ast.Name)]
            if plain and any(isinstance(i.value, ast.Call) for i in own):
                sys.exit("a field of " + name + " is declared with a call")
            return found + [i.target.id for i in own]
    source, original = imported(tree, name)
    return fields(wheel, module(wheel, source), original, plain)


def strings(wheel, tree, node, local=()):
    """The strings an expression stands for. local: the statements of the
    function the expression is in, where its names are looked up first."""
    if isinstance(node, ast.Constant) and isinstance(node.value, str):
        return [node.value]
    if isinstance(node, (ast.Tuple, ast.List, ast.Set)):
        return [s for e in node.elts for s in strings(wheel, tree, e.value if isinstance(e, ast.Starred) else e, local)]
    if isinstance(node, ast.Name):
        value = assigned(local, node.id)
        if value is not None:
            return strings(wheel, tree, value, local)
        value = assigned(tree.body, node.id)
        if value is not None:
            return strings(wheel, tree, value)
        source, original = imported(tree, node.id)
        return strings(wheel, module(wheel, source), ast.Name(id=original))
    if isinstance(node, ast.BinOp) and isinstance(node.op, (ast.BitOr, ast.Add)):
        return strings(wheel, tree, node.left, local) + strings(wheel, tree, node.right, local)
    if isinstance(node, ast.BinOp) and isinstance(node.op, ast.Sub):
        without = set(strings(wheel, tree, node.right, local))
        return [s for s in strings(wheel, tree, node.left, local) if s not in without]
    if isinstance(node, ast.Attribute) and node.attr == "model_fields" and isinstance(node.value, ast.Name):
        return fields(wheel, tree, node.value.id)
    if isinstance(node, (ast.ListComp, ast.SetComp, ast.GeneratorExp)) and len(node.generators) == 1:
        # [f for f in <list> if f not in <list>]
        loop = node.generators[0]
        if isinstance(loop.target, ast.Name) and isinstance(node.elt, ast.Name) and node.elt.id == loop.target.id:
            found = strings(wheel, tree, loop.iter, local)
            for test in loop.ifs:
                if not (isinstance(test, ast.Compare) and isinstance(test.left, ast.Name) and test.left.id == loop.target.id
                        and len(test.ops) == 1 and isinstance(test.ops[0], ast.NotIn)):
                    sys.exit("cannot read this condition: " + ast.unparse(test)[:200])
                without = set(strings(wheel, tree, test.comparators[0], local))
                found = [s for s in found if s not in without]
            return found
    if isinstance(node, ast.Call):
        called = node.func.value if isinstance(node.func, ast.Subscript) else node.func
        if isinstance(called, ast.Name) and called.id in ("sorted", "frozenset", "tuple", "set", "list"):
            return strings(wheel, tree, node.args[0], local) if node.args else []
        if isinstance(called, ast.Name) and called.id == "wire_names" and len(node.args) == 1 and isinstance(node.args[0], ast.Name):
            # the fields of a dataclass under the names a request has for them
            return fields(wheel, tree, node.args[0].id, plain=True)
        if isinstance(called, ast.Name):
            # a function of the module that returns the list
            for function in tree.body:
                if isinstance(function, ast.FunctionDef) and function.name == called.id:
                    returns = [n for n in ast.walk(function) if isinstance(n, ast.Return)]
                    if len(returns) != 1:
                        sys.exit("cannot read this function, it returns in several places: " + called.id)
                    return strings(wheel, tree, returns[0].value, function.body)
        if isinstance(called, ast.Attribute) and called.attr == "keys" and not node.args:
            # <class>.model_fields.keys()
            return strings(wheel, tree, called.value, local)
    sys.exit("cannot read this expression: " + ast.unparse(node)[:200])


def main(path):
    with open(path, "rb") as f:
        digest = hashlib.sha256(f.read()).hexdigest()
    wheel = zipfile.ZipFile(path)
    version = [n.split("/")[0].removeprefix("litellm-").removesuffix(".dist-info") for n in wheel.namelist() if n.endswith(".dist-info/METADATA")]
    if len(version) != 1:
        sys.exit("no wheel of LiteLLM: " + path)
    tree = module(wheel, SOURCE)
    refused = set(strings(wheel, tree, ast.Name(id=REFUSED)))
    in_metadata = set(strings(wheel, tree, ast.Name(id=IN_METADATA)))
    every = set(strings(wheel, tree, ast.Name(id=ALL)))
    if len(refused) < 100 or not in_metadata <= refused or not refused < every:
        sys.exit("not the lists this script expects: under 100 refused fields, one for metadata that is not refused at all, or no further fields of a deployment")
    lines = [
        "# The fields of a request that set the target, the account or the prices",
        "# of a LiteLLM server, from litellm/proxy/auth/auth_utils.py with the lists",
        "# it is put together from:",
        "#   " + REFUSED + ": what LiteLLM refuses from a client,",
        "#   " + ALL + ": the same and what a deployment holds its",
        "#   credentials and its target in. A client may send those as its own.",
        '# "top" marks a field that counts only at the top level of a request: of the',
        "# first list what a client may use in metadata, where it is a label, and what",
        "# only the second list has. The other fields count in metadata, too.",
        "# The LLM gateway refuses all of them (body.go).",
        "#",
        "# Written by scripts/litellm-fields.py, do not edit by hand.",
        "# LiteLLM " + version[0] + ", wheel " + path.rsplit("/", 1)[-1],
        "# sha256 " + digest,
    ]
    lines += [name + ("" if name in refused - in_metadata else " top") for name in sorted(every)]
    print("\n".join(lines))


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    main(sys.argv[1])
