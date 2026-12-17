extern crate self as codex_protocol;
mod shell_environment;
mod apply;
include!("config.rs");

fn main() -> std::io::Result<()> {
    let result = apply::apply_git_patch(&apply::ApplyGitRequest {
        cwd: std::env::current_dir()?,
        diff: std::fs::read_to_string("../change.patch")?,
        revert: true,
        preflight: false,
    })?;
    eprintln!("{}", result.stderr);
    assert_eq!(result.exit_code, 1);
    assert!(result.conflicted_paths.is_empty());
    assert!(result.applied_paths.is_empty());
    assert!(result.stderr.contains("patch does not apply"));
    Ok(())
}
