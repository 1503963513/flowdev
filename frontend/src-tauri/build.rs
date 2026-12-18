fn main() {
    // Icon changes must invalidate Cargo's cached build output as well as the bundle.
    println!("cargo:rerun-if-changed=icons");
    tauri_build::build()
}
