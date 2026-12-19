class NetductorOp < Formula
  desc "Netductor operator (Mac client) — netductor-op only"
  homepage "https://github.com/PavelNeyman/netductor"
  version "0.9.796"
  license "MIT"
  on_macos do
    on_arm do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.796/netductor-op-darwin-arm64"
      sha256 "8c12cc098d89fb4d92e72ffa29937ed4d3d5501cbaade7eda4f8027e53f05a43"
    end
    on_intel do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.796/netductor-op-darwin-amd64"
      sha256 "6881f964299bdcb295711d61aa565ed524e32bd26584bc81db5dae23137b2b4c"
    end
  end
  def install
    bin.install Dir["netductor-op-*"].first => "netductor-op"
  end
  test do
    assert_match "operator", shell_output("#{bin}/netductor-op version 2>&1")
  end
end
