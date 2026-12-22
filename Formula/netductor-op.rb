class NetductorOp < Formula
  desc "Netductor operator (Mac client) — netductor-op only"
  homepage "https://github.com/PavelNeyman/netductor"
  version "0.9.800"
  license "MIT"
  on_macos do
    on_arm do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.800/netductor-op-darwin-arm64"
      sha256 "1e04d2fa7d3b122425bf87884d7b20d292b1703496310609b459cf86763c84d2"
    end
    on_intel do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.800/netductor-op-darwin-amd64"
      sha256 "7c0a4c1796c8c70ee20c81e19c5f434d6d111f3835b07dffac35e1806a2603c5"
    end
  end
  def install
    bin.install Dir["netductor-op-*"].first => "netductor-op"
  end
  test do
    assert_match "operator", shell_output("#{bin}/netductor-op version 2>&1")
  end
end
