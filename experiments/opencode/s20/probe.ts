import assert from "node:assert/strict"
import { execFileSync } from "node:child_process"
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import path from "node:path"
import { Effect } from "effect"
import { LayerNode } from "@opencode/util/effect/layer-node"
import { Git } from "./packages/core/src/git.ts"
import { AbsolutePath, RelativePath } from "./packages/core/src/schema.ts"

const root = mkdtempSync(path.join(tmpdir(), "s20-"))
const notes = path.join(root, "notes.txt")
const git = (...args: string[]) => execFileSync("git", args, { cwd: root, encoding: "utf8" }).trim()
const read = () => readFileSync(notes, "utf8")
const latest = "agent edit\nmy latest draft\n"

try {
  git("init", "-q", "--template=")
  writeFileSync(notes, "original notes\n")
  writeFileSync(path.join(root, "draft.txt"), "uncommitted draft\n")
  git("add", "notes.txt", "draft.txt")
  const tree = Git.TreeID.make(git("write-tree"))
  git("rm", "--cached", "-q", "notes.txt")
  const absent = Git.TreeID.make(git("write-tree"))
  const directory = AbsolutePath.make(path.join(root, ".git"))
  const repository = new Git.Repository({
    worktree: AbsolutePath.make(root),
    gitDirectory: directory,
    commonDirectory: directory,
  })

  await Effect.runPromise(Effect.gen(function* () {
    const service = yield* Git.Service
    const restore = (id: Git.TreeID) => service.tree.restore({
      repository,
      files: new Map([[RelativePath.make("notes.txt"), id]]),
    })
    writeFileSync(notes, latest)
    yield* restore(tree)
    assert.equal(read(), "original notes\n")
    console.log("PASS readable tree: restored original")

    writeFileSync(notes, latest)
    yield* restore(absent)
    assert.equal(existsSync(notes), false)
    console.log("PASS confirmed absence: removed file")

    writeFileSync(notes, latest)
    git("prune", "--expire=now")
    assert.throws(() => git("cat-file", "-e", tree))
    const result = yield* Effect.flip(restore(tree))
    assert.equal(result.operation, "restore")
    assert.match(result.message, /not a tree object|could not read|bad tree object/i)
    assert.equal(read(), latest)
    console.log("PASS missing tree: restore error, latest draft intact", result.message)
  }).pipe(Effect.provide(LayerNode.compile(Git.node))))
} finally {
  rmSync(root, { recursive: true, force: true })
}
