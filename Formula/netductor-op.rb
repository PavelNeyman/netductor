class NetductorOp < Formula
  desc "Netductor operator (Mac client) — netductor-op only"
  homepage "https://github.com/PavelNeyman/netductor"
  version "0.9.789"
  license "MIT"
  on_macos do
    on_arm do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.789/netductor-op-darwin-arm64"
      sha256 "ad32f02e5f71fcb211aa8be84682553e4a2e8977aa47c9e90b774b5cb509276c"
    end
    on_intel do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.789/netductor-op-darwin-amd64"
      sha256 "aac0e2971297e256ef4d044b5b97e0b2af5380e24bee887c18fac3d5f99f60f4"
    end
  end
  def install
    bin.install Dir["netductor-op-*"].first => "netductor-op"
  end
  test do
    assert_match "operator", shell_output("#{bin}/netductor-op version 2>&1")
  end
end
