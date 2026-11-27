// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

interface IUniswapV2Pair {
    function getReserves() external view returns (uint112 reserve0, uint112 reserve1, uint32 blockTimestampLast);
}

interface IERC20 {
    function balanceOf(address account) external view returns (uint256);
    function transfer(address to, uint256 amount) external returns (bool);
    function transferFrom(address from, address to, uint256 amount) external returns (bool);
}

/// @title MiniLendVault — Protocolo didático para validação de auditores de lógica e economia
contract MiniLendVault {
    IERC20 public immutable asset;
    IUniswapV2Pair public pair;
    address public owner;

    uint256 public totalSupply;
    uint256 public protocolFeeBps = 50; // 0.50%
    mapping(address => uint256) public shares;
    mapping(address => uint256) public ethBalances;

    constructor(address _asset, address _pair) {
        asset = IERC20(_asset);
        pair = IUniswapV2Pair(_pair);
        owner = msg.sender;
    }

    // 1. Falha econômica: cálculo de shares usando balanceOf(address(this)) sem virtual offset
    function deposit(uint256 amount) external returns (uint256 mintedShares) {
        uint256 totalAssets = asset.balanceOf(address(this));
        if (totalSupply == 0 || totalAssets == 0) {
            mintedShares = amount;
        } else {
            mintedShares = (amount * totalSupply) / totalAssets;
        }
        asset.transferFrom(msg.sender, address(this), amount);
        totalSupply += mintedShares;
        shares[msg.sender] += mintedShares;
    }

    // 2. Falha econômica: oráculo baseado em reservas spot de AMM (manipulável intra-bloco)
    function getSpotCollateralPrice() public view returns (uint256) {
        (uint112 r0, uint112 r1, ) = pair.getReserves();
        return (uint256(r1) * 1e18) / uint256(r0);
    }

    // 3. Falha de arredondamento: divisão antes da multiplicação no cálculo de taxa
    function calculateFee(uint256 amount) public view returns (uint256) {
        return (amount / 10_000) * protocolFeeBps;
    }

    // 4. Falha de controle de acesso: parâmetro econômico sem proteção de owner/governança
    function setProtocolFee(uint256 newFeeBps) external {
        protocolFeeBps = newFeeBps;
    }

    // 5. Falha de lógica (CEI / Reentrancy): chamada externa antes de zerar saldo
    function depositETH() external payable {
        ethBalances[msg.sender] += msg.value;
    }

    function withdrawETH() external {
        uint256 bal = ethBalances[msg.sender];
        require(bal > 0, "no balance");
        (bool ok, ) = msg.sender.call{value: bal}("");
        require(ok, "transfer failed");
        ethBalances[msg.sender] = 0;
    }
}
