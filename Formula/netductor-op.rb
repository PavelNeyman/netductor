class NetductorOp < Formula
  desc "Netductor operator (Mac client) — netductor-op only"
  homepage "https://github.com/PavelNeyman/netductor"
  version "0.9.809"
  license "MIT"
  on_macos do
    on_arm do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.809/netductor-op-darwin-arm64"
      sha256 "40be4bf3c64242bd1129b21d64db5bfb61dccdf92a6a0ad2f0c8dd0771e3537e"
    end
    on_intel do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.809/netductor-op-darwin-amd64"
      sha256 "cfcd5f9d22f2a2f62ebb19851c855db0ba0b708722ba2c997c9d1f6157391138"
    end
  end
  def install
    bin.install Dir["netductor-op-*"].first => "netductor-op"
  end
  test do
    assert_match "operator", shell_output("#{bin}/netductor-op version 2>&1")
  end
end
