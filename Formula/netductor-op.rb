class NetductorOp < Formula
  desc "Netductor operator (Mac client) — netductor-op only"
  homepage "https://github.com/PavelNeyman/netductor"
  version "0.9.794"
  license "MIT"
  on_macos do
    on_arm do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.794/netductor-op-darwin-arm64"
      sha256 "eb4f1fc6c11131c1c6ba14f69584a2e495c9edf922e4bd3d9c9783cc499357e7"
    end
    on_intel do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.794/netductor-op-darwin-amd64"
      sha256 "37298bb8133eb2d1111eaf3be841c92e40f87d155bc62ed2b7b5411f5fa3b685"
    end
  end
  def install
    bin.install Dir["netductor-op-*"].first => "netductor-op"
  end
  test do
    assert_match "operator", shell_output("#{bin}/netductor-op version 2>&1")
  end
end
